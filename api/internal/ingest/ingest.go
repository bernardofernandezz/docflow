// Package ingest is the single entry point for new files, whether they come
// from a mailbox or a manual upload: dedupe, store, record, enqueue.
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

	"docflow/internal/queue"
	"docflow/internal/storage"
	"docflow/internal/store"
)

// Accepted is the set of MIME types the extractor can handle.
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

// DetectType trusts the file's magic bytes over the declared type, since mail
// clients often send PDFs as application/octet-stream.
func DetectType(name, declared string, data []byte) string {
	sniffed := http.DetectContentType(data)
	if i := strings.IndexByte(sniffed, ';'); i >= 0 {
		sniffed = sniffed[:i]
	}
	if Accepted[sniffed] {
		return sniffed
	}
	if bytes.HasPrefix(data, []byte("II*\x00")) || bytes.HasPrefix(data, []byte("MM\x00*")) {
		return "image/tiff"
	}
	declared = strings.ToLower(strings.TrimSpace(declared))
	if Accepted[declared] {
		return declared
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".pdf":
		if bytes.Contains(data[:min(len(data), 1024)], []byte("%PDF")) {
			return "application/pdf"
		}
	}
	return sniffed
}

func (i *Ingester) Ingest(ctx context.Context, f File) (Outcome, error) {
	mime := DetectType(f.Name, f.DeclaredType, f.Data)
	if !Accepted[mime] {
		return Outcome{}, fmt.Errorf("%w: %s (%s)", ErrUnsupported, f.Name, mime)
	}
	sum := sha256.Sum256(f.Data)
	sha := hex.EncodeToString(sum[:])

	if existing, err := i.Store.GetDocumentBySHA(ctx, sha); err == nil {
		_ = i.Store.Record(ctx, store.Audit{
			DocumentID: existing.ID, MailboxID: f.MailboxID, Event: store.EventDuplicate, Actor: f.Actor,
			Details: map[string]any{"name": f.Name, "source": f.Source, "from": f.EmailFrom, "subject": f.EmailSubject},
		})
		return Outcome{Document: existing, Duplicate: true}, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return Outcome{}, err
	}

	ext := strings.ToLower(path.Ext(f.Name))
	if ext == "" || len(ext) > 6 {
		ext = map[string]string{"application/pdf": ".pdf", "image/png": ".png", "image/jpeg": ".jpg", "image/tiff": ".tif"}[mime]
	}
	key := "inbox/" + sha + ext
	if err := i.Storage.Put(ctx, key, bytes.NewReader(f.Data), int64(len(f.Data)), mime); err != nil {
		return Outcome{}, fmt.Errorf("store file: %w", err)
	}

	name := path.Base(strings.ReplaceAll(f.Name, "\\", "/"))
	if name == "" || name == "." || name == "/" {
		name = "documento" + ext
	}
	doc, err := i.Store.CreateDocument(ctx, store.NewDocument{
		Source: f.Source, MailboxID: f.MailboxID, MessageID: f.MessageID, EmailFrom: f.EmailFrom,
		EmailSubject: f.EmailSubject, ReceivedAt: f.ReceivedAt, OriginalName: name, StorageKey: key,
		SHA256: sha, MimeType: mime, SizeBytes: int64(len(f.Data)),
	})
	if errors.Is(err, store.ErrDuplicate) {
		// Lost a race with a concurrent ingest of the same file.
		existing, gerr := i.Store.GetDocumentBySHA(ctx, sha)
		return Outcome{Document: existing, Duplicate: true}, gerr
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
		// The document stays pending; the worker's startup sweep re-enqueues it.
		return Outcome{Document: doc}, fmt.Errorf("enqueue: %w", err)
	}
	return Outcome{Document: doc}, nil
}
