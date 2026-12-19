// Package store holds the PostgreSQL data access for documents, users, mailboxes and audit events.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound  = errors.New("not found")
	ErrDuplicate = errors.New("duplicate")
)

type Store struct{ pool *pgxpool.Pool }

func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

const (
	StatusPending    = "pending"
	StatusProcessing = "processing"
	StatusProcessed  = "processed"
	StatusFailed     = "failed"
)

type Document struct {
	ID           string         `json:"id"`
	Source       string         `json:"source"`
	MailboxID    string         `json:"mailbox_id,omitempty"`
	MessageID    string         `json:"message_id,omitempty"`
	EmailFrom    string         `json:"email_from,omitempty"`
	EmailSubject string         `json:"email_subject,omitempty"`
	ReceivedAt   time.Time      `json:"received_at"`
	OriginalName string         `json:"original_name"`
	StoredName   string         `json:"stored_name"`
	StorageKey   string         `json:"storage_key"`
	SHA256       string         `json:"sha256"`
	MimeType     string         `json:"mime_type"`
	SizeBytes    int64          `json:"size_bytes"`
	Status       string         `json:"status"`
	DocType      string         `json:"doc_type"`
	Confidence   float64        `json:"confidence"`
	Fields       map[string]any `json:"fields"`
	TextExcerpt  string         `json:"text_excerpt"`
	PageCount    int            `json:"page_count"`
	OCRUsed      bool           `json:"ocr_used"`
	Attempts     int            `json:"attempts"`
	Error        string         `json:"error,omitempty"`
	CreatedAt    time.Time      `json:"created_at"`
	UpdatedAt    time.Time      `json:"updated_at"`
	ProcessedAt  *time.Time     `json:"processed_at,omitempty"`
}

// DisplayName is the name the user sees: the tidy name once processed, the original before.
func (d Document) DisplayName() string {
	if d.StoredName != "" {
		return d.StoredName
	}
	return d.OriginalName
}

const docColumns = `id::text, source, coalesce(mailbox_id::text, ''), message_id, email_from, email_subject,
	received_at, original_name, stored_name, storage_key, sha256, mime_type, size_bytes, status,
	doc_type, confidence, fields, text_excerpt, page_count, ocr_used, attempts, error,
	created_at, updated_at, processed_at`

func scanDocument(row pgx.Row) (Document, error) {
	var d Document
	var fields []byte
	var conf float32
	err := row.Scan(&d.ID, &d.Source, &d.MailboxID, &d.MessageID, &d.EmailFrom, &d.EmailSubject,
		&d.ReceivedAt, &d.OriginalName, &d.StoredName, &d.StorageKey, &d.SHA256, &d.MimeType, &d.SizeBytes, &d.Status,
		&d.DocType, &conf, &fields, &d.TextExcerpt, &d.PageCount, &d.OCRUsed, &d.Attempts, &d.Error,
		&d.CreatedAt, &d.UpdatedAt, &d.ProcessedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	if err != nil {
		return d, err
	}
	d.Confidence = roundCents(float64(conf))
	d.Fields = map[string]any{}
	if len(fields) > 0 {
		_ = json.Unmarshal(fields, &d.Fields)
	}
	return d, nil
}

type NewDocument struct {
	Source       string
	MailboxID    string
	MessageID    string
	EmailFrom    string
	EmailSubject string
	ReceivedAt   time.Time
	OriginalName string
	StorageKey   string
	SHA256       string
	MimeType     string
	SizeBytes    int64
}

// CreateDocument inserts a pending document. It returns ErrDuplicate when a file
// with the same SHA-256 was already ingested.
func (s *Store) CreateDocument(ctx context.Context, n NewDocument) (Document, error) {
	if n.ReceivedAt.IsZero() {
		n.ReceivedAt = time.Now()
	}
	row := s.pool.QueryRow(ctx, `INSERT INTO documents
		(source, mailbox_id, message_id, email_from, email_subject, received_at, original_name, storage_key, sha256, mime_type, size_bytes)
		VALUES ($1, nullif($2, '')::uuid, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING `+docColumns,
		n.Source, n.MailboxID, n.MessageID, n.EmailFrom, n.EmailSubject, n.ReceivedAt, n.OriginalName, n.StorageKey, n.SHA256, n.MimeType, n.SizeBytes)
	d, err := scanDocument(row)
	if isUniqueViolation(err) {
		return d, ErrDuplicate
	}
	return d, err
}

func (s *Store) GetDocument(ctx context.Context, id string) (Document, error) {
	return scanDocument(s.pool.QueryRow(ctx, `SELECT `+docColumns+` FROM documents WHERE id = $1`, id))
}

func (s *Store) GetDocumentBySHA(ctx context.Context, sha string) (Document, error) {
	return scanDocument(s.pool.QueryRow(ctx, `SELECT `+docColumns+` FROM documents WHERE sha256 = $1`, sha))
}

func (s *Store) MarkProcessing(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `UPDATE documents SET status = 'processing', attempts = attempts + 1,
		error = '', updated_at = now() WHERE id = $1`, id)
	return err
}

type ProcessResult struct {
	DocType     string
	Confidence  float64
	Fields      map[string]any
	TextExcerpt string
	PageCount   int
	OCRUsed     bool
	StorageKey  string
	StoredName  string
}

func (s *Store) MarkProcessed(ctx context.Context, id string, r ProcessResult) error {
	fields, err := json.Marshal(r.Fields)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE documents SET status = 'processed', doc_type = $2, confidence = $3,
		fields = $4, text_excerpt = $5, page_count = $6, ocr_used = $7, storage_key = $8, stored_name = $9,
		error = '', processed_at = now(), updated_at = now() WHERE id = $1`,
		id, r.DocType, r.Confidence, fields, r.TextExcerpt, r.PageCount, r.OCRUsed, r.StorageKey, r.StoredName)
	return err
}

// MarkFailed records an error. When final is false the document returns to
// pending so the queue can retry it.
func (s *Store) MarkFailed(ctx context.Context, id string, msg string, final bool) error {
	status := StatusPending
	if final {
		status = StatusFailed
	}
	_, err := s.pool.Exec(ctx, `UPDATE documents SET status = $2, error = $3, updated_at = now() WHERE id = $1`, id, status, msg)
	return err
}

func (s *Store) ResetForReprocess(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE documents SET status = 'pending', attempts = 0, error = '', updated_at = now()
		WHERE id = $1 AND status <> 'processing'`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// PendingIDs lists documents still waiting, used to re-enqueue after a restart.
func (s *Store) PendingIDs(ctx context.Context, olderThan time.Duration) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id::text FROM documents
		WHERE status IN ('pending', 'processing') AND updated_at < now() - $1::interval`, olderThan.String())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

type DocumentFilter struct {
	Status string
	Type   string
	Query  string
	From   *time.Time
	To     *time.Time
	Limit  int
	Offset int
}

func (f DocumentFilter) where() (string, []any) {
	var w where
	if f.Status != "" {
		w.add("status = $%d", f.Status)
	}
	if f.Type != "" {
		w.add("doc_type = $%d", f.Type)
	}
	if f.Query != "" {
		w.add(`(original_name ILIKE '%%' || $%[1]d::text || '%%' OR stored_name ILIKE '%%' || $%[1]d::text || '%%'
			OR email_from ILIKE '%%' || $%[1]d::text || '%%' OR email_subject ILIKE '%%' || $%[1]d::text || '%%'
			OR fields::text ILIKE '%%' || $%[1]d::text || '%%')`, f.Query)
	}
	if f.From != nil {
		w.add("received_at >= $%d", *f.From)
	}
	if f.To != nil {
		w.add("received_at < $%d", *f.To)
	}
	return w.sql(), w.args
}

func (s *Store) ListDocuments(ctx context.Context, f DocumentFilter) ([]Document, int, error) {
	where, args := f.where()
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM documents`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, pageSize(f.Limit, 50), f.Offset)
	q := fmt.Sprintf(`SELECT %s FROM documents%s ORDER BY received_at DESC, id LIMIT $%d OFFSET $%d`,
		docColumns, where, len(args)-1, len(args))
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	docs := []Document{}
	for rows.Next() {
		d, err := scanDocument(rows)
		if err != nil {
			return nil, 0, err
		}
		docs = append(docs, d)
	}
	return docs, total, rows.Err()
}

type Stats struct {
	Total        int                `json:"total"`
	ByStatus     map[string]int     `json:"by_status"`
	ByType       map[string]int     `json:"by_type"`
	ValueByType  map[string]float64 `json:"value_by_type"`
	Daily        []DailyCount       `json:"daily"`
	LastActivity *time.Time         `json:"last_activity,omitempty"`
}

// DailyCount is one day of the last 14. Value sums valor_total of the documents processed that day.
type DailyCount struct {
	Day    string  `json:"day"`
	Count  int     `json:"count"`
	Failed int     `json:"failed"`
	Value  float64 `json:"value"`
}

// valorTotalIn reads fields.valor_total from the given table alias, ignoring non-numeric values.
func valorTotalIn(table string) string {
	return `CASE WHEN jsonb_typeof(` + table + `.fields->'valor_total') = 'number' THEN (` + table + `.fields->>'valor_total')::numeric END`
}

func roundCents(v float64) float64 { return math.Round(v*100) / 100 }

func (s *Store) Stats(ctx context.Context) (Stats, error) {
	st := Stats{ByStatus: map[string]int{}, ByType: map[string]int{}, ValueByType: map[string]float64{}}
	if err := s.countByStatus(ctx, &st); err != nil {
		return st, err
	}
	if err := s.totalsByType(ctx, &st); err != nil {
		return st, err
	}
	if err := s.pool.QueryRow(ctx, `SELECT max(updated_at) FROM documents`).Scan(&st.LastActivity); err != nil {
		return st, err
	}
	daily, err := s.lastTwoWeeks(ctx)
	st.Daily = daily
	return st, err
}

func (s *Store) countByStatus(ctx context.Context, st *Stats) error {
	rows, err := s.pool.Query(ctx, `SELECT status, count(*) FROM documents GROUP BY status`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			return err
		}
		st.ByStatus[status] = n
		st.Total += n
	}
	return rows.Err()
}

func (s *Store) totalsByType(ctx context.Context, st *Stats) error {
	rows, err := s.pool.Query(ctx, `SELECT doc_type, count(*), coalesce(sum(`+valorTotalIn("documents")+`), 0)::float8
		FROM documents WHERE status = 'processed' GROUP BY doc_type`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var docType string
		var n int
		var value float64
		if err := rows.Scan(&docType, &n, &value); err != nil {
			return err
		}
		st.ByType[docType] = n
		st.ValueByType[docType] = roundCents(value)
	}
	return rows.Err()
}

func (s *Store) lastTwoWeeks(ctx context.Context) ([]DailyCount, error) {
	rows, err := s.pool.Query(ctx, `SELECT to_char(d, 'YYYY-MM-DD'), count(doc.id),
			count(doc.id) FILTER (WHERE doc.status = 'failed'),
			coalesce(sum(`+valorTotalIn("doc")+`) FILTER (WHERE doc.status = 'processed'), 0)::float8
		FROM generate_series(current_date - 13, current_date, '1 day') d
		LEFT JOIN documents doc ON doc.received_at::date = d::date
		GROUP BY d ORDER BY d`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	days := []DailyCount{}
	for rows.Next() {
		var dc DailyCount
		if err := rows.Scan(&dc.Day, &dc.Count, &dc.Failed, &dc.Value); err != nil {
			return nil, err
		}
		days = append(days, dc)
	}
	return days, rows.Err()
}
