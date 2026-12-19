package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type Mailbox struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Provider    string     `json:"provider"`
	Host        string     `json:"host"`
	Port        int        `json:"port"`
	Username    string     `json:"username"`
	AuthType    string     `json:"auth_type"`
	Credentials []byte     `json:"-"`
	Folder      string     `json:"folder"`
	LastUID     uint32     `json:"last_uid"`
	UIDValidity uint32     `json:"-"`
	Enabled     bool       `json:"enabled"`
	LastSyncAt  *time.Time `json:"last_sync_at,omitempty"`
	LastError   string     `json:"last_error,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

const mailboxColumns = `id::text, name, provider, host, port, username, auth_type, credentials, folder,
	last_uid, uid_validity, enabled, last_sync_at, last_error, created_at`

func scanMailbox(row pgx.Row) (Mailbox, error) {
	var m Mailbox
	var lastUID, validity int64
	err := row.Scan(&m.ID, &m.Name, &m.Provider, &m.Host, &m.Port, &m.Username, &m.AuthType, &m.Credentials,
		&m.Folder, &lastUID, &validity, &m.Enabled, &m.LastSyncAt, &m.LastError, &m.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, ErrNotFound
	}
	m.LastUID, m.UIDValidity = uint32(lastUID), uint32(validity)
	return m, err
}

func (s *Store) CreateMailbox(ctx context.Context, m Mailbox) (Mailbox, error) {
	return scanMailbox(s.pool.QueryRow(ctx, `INSERT INTO mailboxes
		(name, provider, host, port, username, auth_type, credentials, folder, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING `+mailboxColumns,
		m.Name, m.Provider, m.Host, m.Port, m.Username, m.AuthType, m.Credentials, m.Folder, m.Enabled))
}

func (s *Store) GetMailbox(ctx context.Context, id string) (Mailbox, error) {
	return scanMailbox(s.pool.QueryRow(ctx, `SELECT `+mailboxColumns+` FROM mailboxes WHERE id = $1`, id))
}

func (s *Store) ListMailboxes(ctx context.Context, onlyEnabled bool) ([]Mailbox, error) {
	q := `SELECT ` + mailboxColumns + ` FROM mailboxes`
	if onlyEnabled {
		q += ` WHERE enabled`
	}
	rows, err := s.pool.Query(ctx, q+` ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Mailbox{}
	for rows.Next() {
		m, err := scanMailbox(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) SetMailboxEnabled(ctx context.Context, id string, enabled bool) error {
	tag, err := s.pool.Exec(ctx, `UPDATE mailboxes SET enabled = $2 WHERE id = $1`, id, enabled)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) DeleteMailbox(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM mailboxes WHERE id = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// SaveMailboxCursor stores the highest UID handled so far. A changed
// UIDVALIDITY means the server renumbered the folder, so the caller resets.
func (s *Store) SaveMailboxCursor(ctx context.Context, id string, lastUID, uidValidity uint32) error {
	_, err := s.pool.Exec(ctx, `UPDATE mailboxes SET last_uid = $2, uid_validity = $3 WHERE id = $1`,
		id, int64(lastUID), int64(uidValidity))
	return err
}

func (s *Store) SetMailboxSyncResult(ctx context.Context, id string, syncErr string) error {
	_, err := s.pool.Exec(ctx, `UPDATE mailboxes SET last_sync_at = now(), last_error = $2 WHERE id = $1`, id, syncErr)
	return err
}
