package store

import (
	"context"
	"database/sql"
	"errors"
)

const (
	SettingAdminTokenHash = "admin_token_hash"
)

func (s *Store) GetSetting(ctx context.Context, key string) (string, bool, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, s.timestamp())
	return err
}

// SetSettingIfAbsent stores value only when key does not exist yet. It returns
// true when the value was written.
func (s *Store) SetSettingIfAbsent(ctx context.Context, key, value string) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(key) DO NOTHING`,
		key, value, s.timestamp())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SetAdminTokenHash stores the administrator token hash. When overwrite is
// false an existing hash is preserved and created is false.
func (s *Store) SetAdminTokenHash(ctx context.Context, hash string, overwrite bool) (created bool, err error) {
	if overwrite {
		return true, s.SetSetting(ctx, SettingAdminTokenHash, hash)
	}
	return s.SetSettingIfAbsent(ctx, SettingAdminTokenHash, hash)
}

func (s *Store) AdminTokenHash(ctx context.Context) (string, bool, error) {
	return s.GetSetting(ctx, SettingAdminTokenHash)
}
