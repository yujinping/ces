package store

import (
	"context"
	"database/sql"
	"errors"
)

type DeviceToken struct {
	ID          string  `json:"id"`
	TokenHash   string  `json:"-"`
	Prefix      string  `json:"prefix"`
	Name        string  `json:"name"`
	Group       string  `json:"group,omitempty"`
	MachineID   *string `json:"machine_id,omitempty"`
	MachineName string  `json:"machine_name,omitempty"`
	CreatedAt   string  `json:"created_at"`
	LastUsedAt  *string `json:"last_used_at,omitempty"`
	RevokedAt   *string `json:"revoked_at,omitempty"`
}

// NewDeviceTokenID returns a fresh opaque identifier for a device token row.
func NewDeviceTokenID() string { return newID("tok") }

type DeviceTokenInput struct {
	ID     string
	Hash   string
	Prefix string
	Name   string
	Group  string
}

const deviceTokenColumns = `t.id, t.token_hash, t.token_prefix, t.name, t.group_name, t.machine_id,
	COALESCE(m.name, ''), t.created_at, t.last_used_at, t.revoked_at`

func scanDeviceToken(scanner interface{ Scan(...any) error }) (DeviceToken, error) {
	var tok DeviceToken
	var machineID, lastUsed, revoked sql.NullString
	err := scanner.Scan(&tok.ID, &tok.TokenHash, &tok.Prefix, &tok.Name, &tok.Group, &machineID,
		&tok.MachineName, &tok.CreatedAt, &lastUsed, &revoked)
	if err != nil {
		return DeviceToken{}, err
	}
	tok.MachineID = nullStringPtr(machineID)
	tok.LastUsedAt = nullStringPtr(lastUsed)
	tok.RevokedAt = nullStringPtr(revoked)
	return tok, nil
}

func nullStringPtr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}

func (s *Store) CreateDeviceToken(ctx context.Context, in DeviceTokenInput, actor string) (DeviceToken, error) {
	var out DeviceToken
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		now := s.timestamp()
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO device_tokens (id, token_hash, token_prefix, name, group_name, created_at)
			 VALUES (?, ?, ?, ?, ?, ?)`,
			in.ID, in.Hash, in.Prefix, in.Name, in.Group, now); err != nil {
			return err
		}
		row := tx.QueryRowContext(ctx,
			`SELECT `+deviceTokenColumns+` FROM device_tokens t LEFT JOIN machines m ON m.id = t.machine_id WHERE t.id = ?`, in.ID)
		tok, err := scanDeviceToken(row)
		if err != nil {
			return err
		}
		out = tok
		return insertAuditTx(ctx, tx, s.now(), actor, "token.create", "token", tok.ID,
			"created device token "+tok.Prefix, map[string]any{"prefix": tok.Prefix, "name": tok.Name, "group": tok.Group})
	})
	if err != nil {
		return DeviceToken{}, err
	}
	return out, nil
}

func (s *Store) ListDeviceTokens(ctx context.Context) ([]DeviceToken, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+deviceTokenColumns+` FROM device_tokens t LEFT JOIN machines m ON m.id = t.machine_id
		 ORDER BY t.created_at DESC, t.rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]DeviceToken, 0)
	for rows.Next() {
		tok, err := scanDeviceToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, tok)
	}
	return out, rows.Err()
}

func (s *Store) getDeviceTokenByHash(ctx context.Context, q queryer, hash string) (DeviceToken, error) {
	row := q.QueryRowContext(ctx,
		`SELECT `+deviceTokenColumns+` FROM device_tokens t LEFT JOIN machines m ON m.id = t.machine_id
		 WHERE t.token_hash = ?`, hash)
	tok, err := scanDeviceToken(row)
	if errors.Is(err, sql.ErrNoRows) {
		return DeviceToken{}, ErrNotFound
	}
	return tok, err
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// AuthenticateDeviceToken resolves a bearer token hash, rejecting unknown or
// revoked tokens and recording last use.
func (s *Store) AuthenticateDeviceToken(ctx context.Context, tokenHash string) (DeviceToken, error) {
	tok, err := s.getDeviceTokenByHash(ctx, s.db, tokenHash)
	if err != nil {
		return DeviceToken{}, err
	}
	if tok.RevokedAt != nil {
		return DeviceToken{}, ErrTokenRevoked
	}
	if err := s.TouchDeviceToken(ctx, tok.ID); err != nil {
		return DeviceToken{}, err
	}
	now := s.timestamp()
	tok.LastUsedAt = &now
	return tok, nil
}

func (s *Store) TouchDeviceToken(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE device_tokens SET last_used_at = ? WHERE id = ?`, s.timestamp(), id)
	return err
}

// RevokeDeviceToken marks a token revoked. Revoking an already revoked token is
// a no-op and does not write a second audit event.
func (s *Store) RevokeDeviceToken(ctx context.Context, id, actor string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		var revokedAt sql.NullString
		var prefix string
		err := tx.QueryRowContext(ctx, `SELECT revoked_at, token_prefix FROM device_tokens WHERE id = ?`, id).Scan(&revokedAt, &prefix)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if revokedAt.Valid {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE device_tokens SET revoked_at = ? WHERE id = ?`, s.timestamp(), id); err != nil {
			return err
		}
		return insertAuditTx(ctx, tx, s.now(), actor, "token.revoke", "token", id,
			"revoked device token "+prefix, map[string]any{"prefix": prefix})
	})
}
