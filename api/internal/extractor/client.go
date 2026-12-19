// Package extractor calls the Python service that does text extraction, OCR,
// classification and field extraction.
package extractor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"time"
)

type Result struct {
	DocType     string             `json:"doc_type"`
	Label       string             `json:"doc_type_label"`
	Confidence  float64            `json:"confidence"`
	Scores      map[string]float64 `json:"scores"`
	PageCount   int                `json:"page_count"`
	OCRUsed     bool               `json:"ocr_used"`
	TextExcerpt string             `json:"text_excerpt"`
	Fields      map[string]any     `json:"fields"`
}

type Client struct {
	base string
	http *http.Client
}

func New(base string) *Client {
	return &Client{base: base, http: &http.Client{Timeout: 5 * time.Minute}}
}

func (c *Client) Extract(ctx context.Context, filename, mimeType string, file io.Reader) (Result, error) {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, filename))
	h.Set("Content-Type", mimeType)
	part, err := w.CreatePart(h)
	if err != nil {
		return Result{}, err
	}
	if _, err := io.Copy(part, file); err != nil {
		return Result{}, err
	}
	if err := w.Close(); err != nil {
		return Result{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/extract", &body)
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := c.http.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("extractor request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return Result{}, fmt.Errorf("extractor returned %d: %s", resp.StatusCode, bytes.TrimSpace(msg))
	}
	var r Result
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return Result{}, fmt.Errorf("decode extractor response: %w", err)
	}
	if r.Fields == nil {
		r.Fields = map[string]any{}
	}
	return r, nil
}
