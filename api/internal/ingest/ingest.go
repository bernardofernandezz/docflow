// Package ingest is the single entry point for new files, from a mailbox or an
// upload: skip duplicates, store the file, record it and queue it for processing.
package ingest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"
	"time"

	"docflow/internal/naming"
	"docflow/internal/queue"
	"docflow/internal/storage"
	"docflow/internal/store"
)

var Accepted = map[string]bool{
	"application/pdf": true,
	"image/png":       true,
	"image/jpeg":      true,
	"image/tiff":      true,
}

var ErrUnsupported = errors.New("unsupported file type")

type Ingester struct {
	Store   *store.Store
	Storage storage.Storage
	Queue   *queue.Queue
}

type File struct {
	Name         string
	Data         []byte
	DeclaredType string
	Source       string // "email" or "upload"
	MailboxID    string
	MessageID    string
	EmailFrom    string
	EmailSubject string
	ReceivedAt   time.Time
	Actor        string
}

type Outcome struct {
	Document  store.Document
	Duplicate bool
}

// DetectType trusts the file's content over the declared type, because mail
// clients often send PDFs as application/octet-stream.
func DetectType(name, declared string, data []byte) string {
	sniffed, _, _ := strings.Cut(http.DetectContentType(data), ";")
	if Accepted[sniffed] {
		return sniffed
	}
	if isTIFF(data) {
		return "image/tiff"
	}
	declared = strings.ToLower(strings.TrimSpace(declared))
	if Accepted[declared] {
		return declared
	}
	if strings.EqualFold(path.Ext(name), ".pdf") && hasPDFMarker(data) {
		return "application/pdf"
	}
	return sniffed
}

func isTIFF(data []byte) bool {
	return bytes.HasPrefix(data, []byte("II*\x00")) || bytes.HasPrefix(data, []byte("MM\x00*"))
}

// hasPDFMarker finds "%PDF" near the start, for PDFs preceded by a few junk bytes.
func hasPDFMarker(data []byte) bool {
	return bytes.Contains(data[:min(len(data), 1024)], []byte("%PDF"))
}

func (i *Ingester) Ingest(ctx context.Context, f File) (Outcome, error) {
	mime := DetectType(f.Name, f.DeclaredType, f.Data)
	if !Accepted[mime] {
		return Outcome{}, fmt.Errorf("%w: %s (%s)", ErrUnsupported, f.Name, mime)
	}
	sha := sha256Hex(f.Data)

	existing, err := i.Store.GetDocumentBySHA(ctx, sha)
	if err == nil {
		i.recordDuplicate(ctx, existing, f)
		return Outcome{Document: existing, Duplicate: true}, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return Outcome{}, err
	}

	ext := naming.Extension(f.Name, mime)
	key := "inbox/" + sha + ext
	if err := i.Storage.Put(ctx, key, bytes.NewReader(f.Data), int64(len(f.Data)), mime); err != nil {
		return Outcome{}, fmt.Errorf("store file: %w", err)
	}

	name := baseName(f.Name, "documento"+ext)
	doc, err := i.Store.CreateDocument(ctx, store.NewDocument{
		Source: f.Source, MailboxID: f.MailboxID, MessageID: f.MessageID, EmailFrom: f.EmailFrom,
		EmailSubject: f.EmailSubject, ReceivedAt: f.ReceivedAt, OriginalName: name, StorageKey: key,
		SHA256: sha, MimeType: mime, SizeBytes: int64(len(f.Data)),
	})
	if errors.Is(err, store.ErrDuplicate) {
		// The same file arrived twice at the same moment and the other copy won.
		existing, err := i.Store.GetDocumentBySHA(ctx, sha)
		return Outcome{Document: existing, Duplicate: true}, err
	}
	if err != nil {
		return Outcome{}, err
	}

	_ = i.Store.Record(ctx, store.Audit{
		DocumentID: doc.ID, MailboxID: f.MailboxID, Event: store.EventReceived, Actor: f.Actor,
		Details: map[string]any{"name": name, "source": f.Source, "from": f.EmailFrom, "subject": f.EmailSubject,
			"size": len(f.Data), "mime": mime},
	})
	if err := i.Queue.Enqueue(ctx, queue.Job{DocumentID: doc.ID}); err != nil {
		// The document stays pending; the worker re-enqueues pending documents when it starts.
		return Outcome{Document: doc}, fmt.Errorf("enqueue: %w", err)
	}
	return Outcome{Document: doc}, nil
}

func (i *Ingester) recordDuplicate(ctx context.Context, existing store.Document, f File) {
	_ = i.Store.Record(ctx, store.Audit{
		DocumentID: existing.ID, MailboxID: f.MailboxID, Event: store.EventDuplicate, Actor: f.Actor,
		Details: map[string]any{"name": f.Name, "source": f.Source, "from": f.EmailFrom, "subject": f.EmailSubject},
	})
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// baseName strips any folders (Windows or Unix style) from a file name.
func baseName(name, fallback string) string {
	base := path.Base(strings.ReplaceAll(name, "\\", "/"))
	if base == "" || base == "." || base == "/" {
		return fallback
	}
	return base
}
