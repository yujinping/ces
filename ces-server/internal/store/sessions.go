package store

import (
	"context"
	"database/sql"
	"errors"
)

type Session struct {
	SessionHash string
	CSRF        string
	CreatedAt   string
	ExpiresAt   string
	LastSeenAt  string
}

func (s *Store) CreateSession(ctx context.Context, sessionHash, csrf, expiresAt string) error {
	now := s.timestamp()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO admin_sessions (session_hash, csrf_token, created_at, expires_at, last_seen_at)
		 VALUES (?, ?, ?, ?, ?)`, sessionHash, csrf, now, expiresAt, now)
	return err
}

func (s *Store) GetSession(ctx context.Context, sessionHash string) (Session, bool, error) {
	var sess Session
	err := s.db.QueryRowContext(ctx,
		`SELECT session_hash, csrf_token, created_at, expires_at, last_seen_at
		 FROM admin_sessions WHERE session_hash = ?`, sessionHash).
		Scan(&sess.SessionHash, &sess.CSRF, &sess.CreatedAt, &sess.ExpiresAt, &sess.LastSeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, false, nil
	}
	if err != nil {
		return Session{}, false, err
	}
	return sess, true, nil
}

func (s *Store) TouchSession(ctx context.Context, sessionHash string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE admin_sessions SET last_seen_at = ? WHERE session_hash = ?`, s.timestamp(), sessionHash)
	return err
}

func (s *Store) DeleteSession(ctx context.Context, sessionHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM admin_sessions WHERE session_hash = ?`, sessionHash)
	return err
}

func (s *Store) DeleteExpiredSessions(ctx context.Context, before string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM admin_sessions WHERE expires_at < ?`, before)
	return err
}
