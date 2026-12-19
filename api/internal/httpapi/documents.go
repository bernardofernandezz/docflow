package httpapi

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"docflow/internal/export"
	"docflow/internal/ingest"
	"docflow/internal/queue"
	"docflow/internal/store"
)

const (
	maxFilesPerUpload = 20
	maxExportRows     = 50_000
	exportBatchSize   = 1000
)

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	st, err := s.Store.Stats(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) listDocuments(w http.ResponseWriter, r *http.Request) {
	f, err := documentFilter(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	docs, total, err := s.Store.ListDocuments(r.Context(), f)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": docs, "total": total})
}

func (s *Server) getDocument(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	doc, err := s.Store.GetDocument(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	events, _, err := s.Store.ListAudit(r.Context(), store.AuditFilter{DocumentID: id, Limit: 200})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": doc, "events": events})
}

func (s *Server) downloadDocument(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	doc, err := s.Store.GetDocument(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	file, err := s.Storage.Get(r.Context(), doc.StorageKey)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer file.Close()

	name := doc.DisplayName()
	disposition := "attachment"
	if r.URL.Query().Get("inline") == "1" {
		disposition = "inline"
	}
	w.Header().Set("Content-Type", doc.MimeType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	s.audit(r, store.Audit{DocumentID: id, Event: store.EventDownloaded, Details: map[string]any{"name": name}})
	_, _ = io.Copy(w, file)
}

type uploadResult struct {
	Name      string          `json:"name"`
	Document  *store.Document `json:"document,omitempty"`
	Duplicate bool            `json:"duplicate,omitempty"`
	Error     string          `json:"error,omitempty"`
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, int64(s.MaxBytes)*maxFilesPerUpload+1<<20)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "envie os arquivos como multipart/form-data no campo \"file\"")
		return
	}
	files := r.MultipartForm.File["file"]
	if len(files) == 0 {
		writeError(w, http.StatusBadRequest, "nenhum arquivo enviado")
		return
	}
	results := make([]uploadResult, 0, len(files))
	for _, fh := range files {
		results = append(results, s.ingestUpload(r, fh))
	}
	writeJSON(w, http.StatusCreated, map[string]any{"results": results})
}

func (s *Server) ingestUpload(r *http.Request, fh *multipart.FileHeader) uploadResult {
	res := uploadResult{Name: fh.Filename}
	if fh.Size > int64(s.MaxBytes) {
		res.Error = fmt.Sprintf("arquivo maior que %d MB", s.MaxBytes>>20)
		return res
	}
	data, err := readUploadedFile(fh)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	out, err := s.Ingester.Ingest(r.Context(), ingest.File{
		Name: fh.Filename, Data: data, DeclaredType: fh.Header.Get("Content-Type"),
		Source: "upload", ReceivedAt: time.Now(), Actor: actor(r),
	})
	switch {
	case errors.Is(err, ingest.ErrUnsupported):
		res.Error = "tipo de arquivo não suportado (use PDF, PNG, JPG ou TIFF)"
	case err != nil && out.Document.ID == "":
		slog.Error("ingest upload", "err", err)
		res.Error = "falha ao receber o arquivo"
	default:
		res.Document, res.Duplicate = &out.Document, out.Duplicate
	}
	return res
}

func readUploadedFile(fh *multipart.FileHeader) ([]byte, error) {
	f, err := fh.Open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

func (s *Server) reprocess(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	err := s.Store.ResetForReprocess(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusConflict, "documento inexistente ou em processamento")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, store.Audit{DocumentID: id, Event: store.EventReprocessReq})
	if err := s.Queue.Enqueue(r.Context(), queue.Job{DocumentID: id}); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": store.StatusPending})
}

func (s *Server) exportXLSX(w http.ResponseWriter, r *http.Request) {
	f, err := documentFilter(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	docs, err := s.allDocuments(r, f)
	if err != nil {
		s.fail(w, err)
		return
	}
	name := fmt.Sprintf("docflow-%s.xlsx", time.Now().Format("2006-01-02-1504"))
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	if err := export.WriteXLSX(w, docs); err != nil {
		slog.Error("export", "err", err)
		return
	}
	s.audit(r, store.Audit{Event: store.EventExported,
		Details: map[string]any{"rows": len(docs), "filters": r.URL.RawQuery}})
}

func (s *Server) allDocuments(r *http.Request, f store.DocumentFilter) ([]store.Document, error) {
	var all []store.Document
	f.Limit, f.Offset = exportBatchSize, 0
	for {
		docs, total, err := s.Store.ListDocuments(r.Context(), f)
		if err != nil {
			return nil, err
		}
		all = append(all, docs...)
		f.Offset += len(docs)
		if len(docs) == 0 || f.Offset >= total || f.Offset >= maxExportRows {
			return all, nil
		}
	}
}

func documentFilter(q url.Values) (store.DocumentFilter, error) {
	f := store.DocumentFilter{
		Status: q.Get("status"),
		Type:   q.Get("type"),
		Query:  strings.TrimSpace(q.Get("q")),
		Limit:  intParam(q, "limit", 50),
		Offset: intParam(q, "offset", 0),
	}
	from, err := dateParam(q, "from")
	if err != nil {
		return f, err
	}
	to, err := dateParam(q, "to")
	if err != nil {
		return f, err
	}
	if to != nil {
		endOfDay := to.AddDate(0, 0, 1)
		to = &endOfDay
	}
	f.From, f.To = from, to
	return f, nil
}

func dateParam(q url.Values, key string) (*time.Time, error) {
	v := q.Get(key)
	if v == "" {
		return nil, nil
	}
	t, err := time.ParseInLocation("2006-01-02", v, time.Local)
	if err != nil {
		return nil, fmt.Errorf("%s: use AAAA-MM-DD", key)
	}
	return &t, nil
}

func intParam(q url.Values, key string, def int) int {
	if v, err := strconv.Atoi(q.Get(key)); err == nil && v >= 0 {
		return v
	}
	return def
}

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	events, total, err := s.Store.ListAudit(r.Context(), store.AuditFilter{
		DocumentID: q.Get("document_id"),
		Event:      q.Get("event"),
		Limit:      intParam(q, "limit", 100),
		Offset:     intParam(q, "offset", 0),
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": events, "total": total})
}
