package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/yujinping/ces/internal/protocol"
)

type Machine struct {
	ID             string  `json:"id"`
	InstallID      string  `json:"install_id"`
	Name           string  `json:"name"`
	Hostname       string  `json:"hostname"`
	OS             string  `json:"os"`
	Arch           string  `json:"arch"`
	ClientVersion  string  `json:"client_version"`
	Group          string  `json:"group,omitempty"`
	LastSeenAt     *string `json:"last_seen_at,omitempty"`
	LastSyncStatus string  `json:"last_sync_status"`
	CreatedAt      string  `json:"created_at"`
	UpdatedAt      string  `json:"updated_at"`
}

const machineColumns = `id, install_id, name, hostname, os, arch, client_version, group_name, last_seen_at, last_sync_status, created_at, updated_at`

func scanMachine(scanner interface{ Scan(...any) error }) (Machine, error) {
	var m Machine
	var lastSeen sql.NullString
	err := scanner.Scan(&m.ID, &m.InstallID, &m.Name, &m.Hostname, &m.OS, &m.Arch, &m.ClientVersion,
		&m.Group, &lastSeen, &m.LastSyncStatus, &m.CreatedAt, &m.UpdatedAt)
	if err != nil {
		return Machine{}, err
	}
	m.LastSeenAt = nullStringPtr(lastSeen)
	return m, nil
}

func (s *Store) GetMachine(ctx context.Context, id string) (Machine, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+machineColumns+` FROM machines WHERE id = ?`, id)
	m, err := scanMachine(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Machine{}, ErrNotFound
	}
	return m, err
}

func (s *Store) ListMachines(ctx context.Context) ([]Machine, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+machineColumns+` FROM machines ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Machine, 0)
	for rows.Next() {
		m, err := scanMachine(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func getMachineTx(ctx context.Context, tx *sql.Tx, id string) (Machine, error) {
	row := tx.QueryRowContext(ctx, `SELECT `+machineColumns+` FROM machines WHERE id = ?`, id)
	m, err := scanMachine(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Machine{}, ErrNotFound
	}
	return m, err
}

// ResolveMachineForSync binds an unbound token on first sync and enforces that
// a bound token is only used by the same install_id afterwards.
func (s *Store) ResolveMachineForSync(ctx context.Context, tokenID string, info protocol.MachineInfo) (Machine, error) {
	var out Machine
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		now := s.timestamp()
		var machineID, revokedAt sql.NullString
		var tokenName, tokenGroup string
		err := tx.QueryRowContext(ctx,
			`SELECT machine_id, revoked_at, name, group_name FROM device_tokens WHERE id = ?`, tokenID).
			Scan(&machineID, &revokedAt, &tokenName, &tokenGroup)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if revokedAt.Valid {
			return ErrTokenRevoked
		}
		if machineID.Valid {
			m, err := getMachineTx(ctx, tx, machineID.String)
			if err != nil {
				return err
			}
			if m.InstallID != info.InstallID {
				return ErrInstallIDConflict
			}
			name := m.Name
			if strings.TrimSpace(info.Name) != "" {
				name = strings.TrimSpace(info.Name)
			}
			if _, err := tx.ExecContext(ctx,
				`UPDATE machines SET name = ?, hostname = ?, os = ?, arch = ?, client_version = ?, last_seen_at = ?, updated_at = ?
				 WHERE id = ?`,
				name, info.Hostname, info.OS, info.Arch, info.ClientVersion, now, now, m.ID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE device_tokens SET last_used_at = ? WHERE id = ?`, now, tokenID); err != nil {
				return err
			}
			m.Name, m.Hostname, m.OS, m.Arch, m.ClientVersion = name, info.Hostname, info.OS, info.Arch, info.ClientVersion
			m.LastSeenAt = &now
			m.UpdatedAt = now
			out = m
			return nil
		}
		installID := strings.TrimSpace(info.InstallID)
		if installID == "" {
			return ErrInvalid
		}
		var existing string
		err = tx.QueryRowContext(ctx, `SELECT id FROM machines WHERE install_id = ?`, installID).Scan(&existing)
		if err == nil {
			return ErrInstallIDConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		name := strings.TrimSpace(info.Name)
		if name == "" {
			name = strings.TrimSpace(tokenName)
		}
		if name == "" {
			name = strings.TrimSpace(info.Hostname)
		}
		if name == "" {
			name = "machine-" + randomHex(3)
		}
		id := newID("m")
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO machines (id, install_id, name, hostname, os, arch, client_version, group_name, last_seen_at, last_sync_status, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?)`,
			id, installID, name, info.Hostname, info.OS, info.Arch, info.ClientVersion, tokenGroup, now, now, now); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx,
			`UPDATE device_tokens SET machine_id = ?, last_used_at = ? WHERE id = ? AND machine_id IS NULL`,
			id, now, tokenID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrConflict
		}
		out = Machine{
			ID: id, InstallID: installID, Name: name, Hostname: info.Hostname, OS: info.OS, Arch: info.Arch,
			ClientVersion: info.ClientVersion, Group: tokenGroup, LastSeenAt: &now,
			CreatedAt: now, UpdatedAt: now,
		}
		return nil
	})
	if err != nil {
		return Machine{}, err
	}
	return out, nil
}

// ReplaceInventoryTx swaps a machine's reported inventory inside tx.
func replaceInventoryTx(ctx context.Context, tx *sql.Tx, now string, machineID string, items []protocol.InventoryItem) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM machine_inventory WHERE machine_id = ?`, machineID); err != nil {
		return err
	}
	for _, item := range items {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO machine_inventory (machine_id, kind, item_id, version, path, managed, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT(machine_id, kind, item_id) DO UPDATE SET
			   version = excluded.version, path = excluded.path, managed = excluded.managed, updated_at = excluded.updated_at`,
			machineID, item.Kind, item.ID, item.Version, item.Path, boolToInt(item.Managed), now)
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ListInventory(ctx context.Context, machineID string) ([]protocol.InventoryItem, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT kind, item_id, version, path, managed FROM machine_inventory WHERE machine_id = ? ORDER BY kind, item_id`, machineID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]protocol.InventoryItem, 0)
	for rows.Next() {
		var item protocol.InventoryItem
		var managed int
		if err := rows.Scan(&item.Kind, &item.ID, &item.Version, &item.Path, &managed); err != nil {
			return nil, err
		}
		item.Managed = managed != 0
		out = append(out, item)
	}
	return out, rows.Err()
}
