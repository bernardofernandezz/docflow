package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Audit event names. Keep these stable: the dashboard and exports key off them.
const (
	EventReceived        = "received"
	EventDuplicate       = "duplicate_skipped"
	EventProcessingStart = "processing_started"
	EventExtracted       = "extracted"
	EventClassified      = "classified"
	EventRenamed         = "renamed"
	EventProcessed       = "processed"
	EventFailed          = "failed"
	EventRetryScheduled  = "retry_scheduled"
	EventReprocessReq    = "reprocess_requested"
	EventDownloaded      = "downloaded"
	EventExported        = "exported"
	EventMailboxSynced   = "mailbox_synced"
	EventMailboxError    = "mailbox_error"
	EventMailboxCreated  = "mailbox_created"
	EventMailboxDeleted  = "mailbox_deleted"
	EventMailboxUpdated  = "mailbox_updated"

	EventSetupCompleted  = "setup_completed"
	EventLogin           = "login"
	EventLoginFailed     = "login_failed"
	EventLogout          = "logout"
	EventPasswordChanged = "password_changed"
	EventPasswordReset   = "password_reset"
	EventUserCreated     = "user_created"
	EventUserUpdated     = "user_updated"
)

type AuditEvent struct {
	ID         int64          `json:"id"`
	DocumentID string         `json:"document_id,omitempty"`
	MailboxID  string         `json:"mailbox_id,omitempty"`
	Event      string         `json:"event"`
	Actor      string         `json:"actor"`
	Details    map[string]any `json:"details"`
	CreatedAt  time.Time      `json:"created_at"`
	// Joined for display.
	DocumentName string `json:"document_name,omitempty"`
}

type Audit struct {
	DocumentID string
	MailboxID  string
	Event      string
	Actor      string
	Details    map[string]any
}

func (s *Store) Record(ctx context.Context, a Audit) error {
	if a.Actor == "" {
		a.Actor = "system"
	}
	if a.Details == nil {
		a.Details = map[string]any{}
	}
	details, err := json.Marshal(a.Details)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO audit_events (document_id, mailbox_id, event, actor, details)
		VALUES (nullif($1, '')::uuid, nullif($2, '')::uuid, $3, $4, $5)`,
		a.DocumentID, a.MailboxID, a.Event, a.Actor, details)
	return err
}

type AuditFilter struct {
	DocumentID string
	Event      string
	Limit      int
	Offset     int
}

func (s *Store) ListAudit(ctx context.Context, f AuditFilter) ([]AuditEvent, int, error) {
	var conds []string
	var args []any
	if f.DocumentID != "" {
		args = append(args, f.DocumentID)
		conds = append(conds, fmt.Sprintf("a.document_id = $%d", len(args)))
	}
	if f.Event != "" {
		args = append(args, f.Event)
		conds = append(conds, fmt.Sprintf("a.event = $%d", len(args)))
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events a`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 100
	}
	args = append(args, f.Limit, f.Offset)
	q := fmt.Sprintf(`SELECT a.id, coalesce(a.document_id::text, ''), coalesce(a.mailbox_id::text, ''), a.event, a.actor,
		a.details, a.created_at, coalesce(nullif(d.stored_name, ''), d.original_name, '')
		FROM audit_events a LEFT JOIN documents d ON d.id = a.document_id%s
		ORDER BY a.created_at DESC, a.id DESC LIMIT $%d OFFSET $%d`, where, len(args)-1, len(args))
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	events := []AuditEvent{}
	for rows.Next() {
		var e AuditEvent
		var details []byte
		if err := rows.Scan(&e.ID, &e.DocumentID, &e.MailboxID, &e.Event, &e.Actor, &details, &e.CreatedAt, &e.DocumentName); err != nil {
			return nil, 0, err
		}
		e.Details = map[string]any{}
		_ = json.Unmarshal(details, &e.Details)
		events = append(events, e)
	}
	return events, total, rows.Err()
}
