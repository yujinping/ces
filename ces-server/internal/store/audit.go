package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

type AuditEvent struct {
	ID         string          `json:"id"`
	Actor      string          `json:"actor"`
	Action     string          `json:"action"`
	EntityType string          `json:"entity_type"`
	EntityID   string          `json:"entity_id"`
	Summary    string          `json:"summary"`
	Detail     json.RawMessage `json:"detail"`
	CreatedAt  string          `json:"created_at"`
}

func insertAuditTx(ctx context.Context, tx *sql.Tx, now time.Time, actor, action, entityType, entityID, summary string, detail any) error {
	raw := []byte("{}")
	if detail != nil {
		b, err := json.Marshal(detail)
		if err != nil {
			return err
		}
		raw = b
	}
	if actor == "" {
		actor = "system"
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO audit_events (id, actor, action, entity_type, entity_id, summary, detail_json, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		newID("aud"), actor, action, entityType, entityID, summary, string(raw),
		now.UTC().Format(time.RFC3339Nano))
	return err
}

// AddAudit records an audit event outside of a larger transaction.
func (s *Store) AddAudit(ctx context.Context, actor, action, entityType, entityID, summary string, detail any) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		return insertAuditTx(ctx, tx, s.now(), actor, action, entityType, entityID, summary, detail)
	})
}

func (s *Store) ListAudit(ctx context.Context, limit int) ([]AuditEvent, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, actor, action, entity_type, entity_id, summary, detail_json, created_at
		 FROM audit_events ORDER BY created_at DESC, rowid DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := make([]AuditEvent, 0, limit)
	for rows.Next() {
		var ev AuditEvent
		var detail string
		if err := rows.Scan(&ev.ID, &ev.Actor, &ev.Action, &ev.EntityType, &ev.EntityID, &ev.Summary, &detail, &ev.CreatedAt); err != nil {
			return nil, err
		}
		ev.Detail = json.RawMessage(detail)
		events = append(events, ev)
	}
	return events, rows.Err()
}
