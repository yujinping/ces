package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/yujinping/ces/internal/protocol"
)

type DesiredState struct {
	ID        string
	MachineID string
	CreatedAt string
	Payload   []byte
}

type ReportOutcome struct {
	Accepted  int
	Current   bool
	RunStatus string
}

type SyncRunView struct {
	ID          string  `json:"id"`
	StateID     string  `json:"state_id"`
	MachineID   string  `json:"machine_id"`
	MachineName string  `json:"machine_name"`
	Trigger     string  `json:"trigger"`
	Status      string  `json:"status"`
	StartedAt   string  `json:"started_at"`
	FinishedAt  *string `json:"finished_at,omitempty"`
}

// CreateDesiredState persists the expected state snapshot, its sync run and the
// machine inventory in one transaction.
func (s *Store) CreateDesiredState(ctx context.Context, stateID, machineID string, payload []byte, inventory []protocol.InventoryItem) (string, error) {
	runID := newID("run")
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		now := s.timestamp()
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO desired_states (id, machine_id, created_at, payload_json) VALUES (?, ?, ?, ?)`,
			stateID, machineID, now, string(payload)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO sync_runs (id, state_id, machine_id, trigger, status, started_at) VALUES (?, ?, ?, 'sync', 'pending', ?)`,
			runID, stateID, machineID, now); err != nil {
			return err
		}
		if err := replaceInventoryTx(ctx, tx, now, machineID, inventory); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE machines SET last_seen_at = ?, updated_at = ? WHERE id = ?`, now, now, machineID)
		return err
	})
	if err != nil {
		return "", err
	}
	return runID, nil
}

func (s *Store) GetDesiredState(ctx context.Context, id string) (DesiredState, error) {
	var st DesiredState
	var payload string
	err := s.db.QueryRowContext(ctx,
		`SELECT id, machine_id, created_at, payload_json FROM desired_states WHERE id = ?`, id).
		Scan(&st.ID, &st.MachineID, &st.CreatedAt, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return DesiredState{}, ErrNotFound
	}
	if err != nil {
		return DesiredState{}, err
	}
	st.Payload = []byte(payload)
	return st, nil
}

func (s *Store) LatestStateID(ctx context.Context, machineID string) (string, bool, error) {
	var id string
	err := s.db.QueryRowContext(ctx,
		`SELECT id FROM desired_states WHERE machine_id = ? ORDER BY created_at DESC, rowid DESC LIMIT 1`, machineID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return id, true, nil
}

// RecordReport stores per-item sync results for a state. Repeated reports for
// the same state_id are idempotent (rows are upserted on the item identity).
// Results for an old state are kept for history but do not overwrite the
// machine's current status.
func (s *Store) RecordReport(ctx context.Context, stateID, machineID string, results []protocol.SyncResult) (ReportOutcome, error) {
	var outcome ReportOutcome
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var stateMachine string
		err := tx.QueryRowContext(ctx, `SELECT machine_id FROM desired_states WHERE id = ?`, stateID).Scan(&stateMachine)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if stateMachine != machineID {
			return ErrForbidden
		}
		var runID string
		if err := tx.QueryRowContext(ctx, `SELECT id FROM sync_runs WHERE state_id = ?`, stateID).Scan(&runID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		var latestID string
		err = tx.QueryRowContext(ctx,
			`SELECT id FROM desired_states WHERE machine_id = ? ORDER BY created_at DESC, rowid DESC LIMIT 1`, machineID).Scan(&latestID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		current := latestID == stateID

		now := s.timestamp()
		okCount, blockedCount := 0, 0
		for _, res := range results {
			switch res.Status {
			case "ok":
				okCount++
			case "blocked":
				blockedCount++
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO sync_results (id, state_id, sync_run_id, machine_id, surface, kind, item_id, action, status, from_version, to_version, reason, created_at, updated_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				 ON CONFLICT(state_id, surface, kind, item_id) DO UPDATE SET
				   action = excluded.action, status = excluded.status, from_version = excluded.from_version,
				   to_version = excluded.to_version, reason = excluded.reason, updated_at = excluded.updated_at`,
				newID("res"), stateID, runID, machineID, res.Surface, res.Kind, res.ID, res.Action, res.Status,
				res.From, res.To, res.Reason, now, now); err != nil {
				return err
			}
		}
		outcome.Accepted = len(results)
		outcome.Current = current

		runStatus := "succeeded"
		switch {
		case okCount == len(results):
			runStatus = "succeeded"
		case blockedCount == len(results):
			runStatus = "blocked"
		case okCount == 0:
			runStatus = "failed"
		default:
			runStatus = "partial"
		}
		if current {
			outcome.RunStatus = runStatus
			if _, err := tx.ExecContext(ctx,
				`UPDATE sync_runs SET status = ?, finished_at = ? WHERE id = ?`, runStatus, now, runID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE machines SET last_sync_status = ?, last_seen_at = ?, updated_at = ? WHERE id = ?`,
				runStatus, now, now, machineID); err != nil {
				return err
			}
			for _, res := range results {
				if res.Status != "ok" || res.Surface != "tool" || res.To == "" {
					continue
				}
				if _, err := tx.ExecContext(ctx,
					`INSERT INTO machine_inventory (machine_id, kind, item_id, version, path, managed, updated_at)
					 VALUES (?, 'tool', ?, ?, '', 1, ?)
					 ON CONFLICT(machine_id, kind, item_id) DO UPDATE SET
					   version = excluded.version, managed = 1, updated_at = excluded.updated_at`,
					machineID, res.ID, res.To, now); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return ReportOutcome{}, err
	}
	return outcome, nil
}

func (s *Store) ListSyncRuns(ctx context.Context, limit int) ([]SyncRunView, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT r.id, r.state_id, r.machine_id, COALESCE(m.name, ''), r.trigger, r.status, r.started_at, r.finished_at
		 FROM sync_runs r LEFT JOIN machines m ON m.id = r.machine_id
		 ORDER BY r.started_at DESC, r.rowid DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SyncRunView, 0, limit)
	for rows.Next() {
		var v SyncRunView
		var finished sql.NullString
		if err := rows.Scan(&v.ID, &v.StateID, &v.MachineID, &v.MachineName, &v.Trigger, &v.Status, &v.StartedAt, &finished); err != nil {
			return nil, err
		}
		v.FinishedAt = nullStringPtr(finished)
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) LatestSyncRun(ctx context.Context, machineID string) (SyncRunView, bool, error) {
	var v SyncRunView
	var finished sql.NullString
	err := s.db.QueryRowContext(ctx,
		`SELECT r.id, r.state_id, r.machine_id, COALESCE(m.name, ''), r.trigger, r.status, r.started_at, r.finished_at
		 FROM sync_runs r LEFT JOIN machines m ON m.id = r.machine_id
		 WHERE r.machine_id = ? ORDER BY r.started_at DESC, r.rowid DESC LIMIT 1`, machineID).
		Scan(&v.ID, &v.StateID, &v.MachineID, &v.MachineName, &v.Trigger, &v.Status, &v.StartedAt, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return SyncRunView{}, false, nil
	}
	if err != nil {
		return SyncRunView{}, false, err
	}
	v.FinishedAt = nullStringPtr(finished)
	return v, true, nil
}

func (s *Store) ListResultsForState(ctx context.Context, stateID string) ([]protocol.SyncResult, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT surface, kind, item_id, action, status, from_version, to_version, reason
		 FROM sync_results WHERE state_id = ? ORDER BY surface, kind, item_id`, stateID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.SyncResult, 0)
	for rows.Next() {
		var r protocol.SyncResult
		if err := rows.Scan(&r.Surface, &r.Kind, &r.ID, &r.Action, &r.Status, &r.From, &r.To, &r.Reason); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MarkTimedOutRuns moves pending sync runs older than before to timeout. It
// returns the number of runs affected.
func (s *Store) MarkTimedOutRuns(ctx context.Context, before string) (int64, error) {
	var affected int64
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx,
			`SELECT id, state_id, machine_id FROM sync_runs WHERE status = 'pending' AND started_at < ?`, before)
		if err != nil {
			return err
		}
		type pending struct{ id, stateID, machineID string }
		stale := make([]pending, 0)
		for rows.Next() {
			var p pending
			if err := rows.Scan(&p.id, &p.stateID, &p.machineID); err != nil {
				rows.Close()
				return err
			}
			stale = append(stale, p)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		now := s.timestamp()
		for _, p := range stale {
			if _, err := tx.ExecContext(ctx,
				`UPDATE sync_runs SET status = 'timeout', finished_at = ? WHERE id = ?`, now, p.id); err != nil {
				return err
			}
			var latestID string
			if err := tx.QueryRowContext(ctx,
				`SELECT id FROM desired_states WHERE machine_id = ? ORDER BY created_at DESC, rowid DESC LIMIT 1`, p.machineID).Scan(&latestID); err == nil && latestID == p.stateID {
				if _, err := tx.ExecContext(ctx,
					`UPDATE machines SET last_sync_status = 'timeout', updated_at = ? WHERE id = ?`, now, p.machineID); err != nil {
					return err
				}
			}
			affected++
		}
		return nil
	})
	return affected, err
}
