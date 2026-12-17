package store

import "context"

func (s *Store) CountMachines(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM machines`).Scan(&n)
	return n, err
}

func (s *Store) CountTools(ctx context.Context, kind string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tools WHERE kind = ?`, kind).Scan(&n)
	return n, err
}

func (s *Store) CountEnabledTools(ctx context.Context, kind string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tools WHERE kind = ? AND enabled = 1`, kind).Scan(&n)
	return n, err
}

// CountFailedLatestRuns counts machines whose latest sync run failed, was
// partial or timed out.
func (s *Store) CountFailedLatestRuns(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM sync_runs r
		WHERE r.status IN ('failed', 'partial', 'timeout')
		  AND r.state_id = (
		    SELECT ds.id FROM desired_states ds
		    WHERE ds.machine_id = r.machine_id
		    ORDER BY ds.created_at DESC, ds.rowid DESC LIMIT 1
		  )`).Scan(&n)
	return n, err
}

func (s *Store) CountAudit(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events`).Scan(&n)
	return n, err
}
