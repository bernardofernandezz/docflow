package mail

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/backend/memory"
	"github.com/emersion/go-imap/client"
	"github.com/emersion/go-imap/server"

	"docflow/internal/ingest"
	"docflow/internal/store"
)

type fakeIngester struct {
	mu    sync.Mutex
	files []ingest.File
	fail  bool
}

func (f *fakeIngester) Ingest(_ context.Context, file ingest.File) (ingest.Outcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return ingest.Outcome{}, errors.New("storage down")
	}
	if !ingest.Accepted[ingest.DetectType(file.Name, file.DeclaredType, file.Data)] {
		return ingest.Outcome{}, ingest.ErrUnsupported
	}
	f.files = append(f.files, file)
	return ingest.Outcome{}, nil
}

func fakePDF() []byte {
	return append([]byte("%PDF-1.4\n"), bytes.Repeat([]byte("0"), 400)...)
}

func message(subject string, attachments map[string][]byte, inlinePNG bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "From: Fornecedor <nf@fornecedor.com.br>\r\nTo: fiscal@escritorio.com.br\r\n")
	fmt.Fprintf(&b, "Subject: %s\r\nDate: %s\r\nMessage-ID: <%d@test>\r\n", subject, time.Now().Format(time.RFC1123Z), time.Now().UnixNano())
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=XYZ\r\n\r\n")
	b.WriteString("--XYZ\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nSegue em anexo.\r\n")
	if inlinePNG {
		b.WriteString("--XYZ\r\nContent-Type: image/png\r\nContent-Disposition: inline\r\nContent-Transfer-Encoding: base64\r\n\r\n")
		b.WriteString(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x89}, 300)) + "\r\n")
	}
	for name, data := range attachments {
		fmt.Fprintf(&b, "--XYZ\r\nContent-Type: application/octet-stream; name=\"%s\"\r\n", name)
		fmt.Fprintf(&b, "Content-Disposition: attachment; filename=\"%s\"\r\nContent-Transfer-Encoding: base64\r\n\r\n", name)
		b.WriteString(base64.StdEncoding.EncodeToString(data) + "\r\n")
	}
	b.WriteString("--XYZ--\r\n")
	return b.String()
}

// startServer runs an in-memory IMAP server (user "username", password "password").
func startServer(t *testing.T) *client.Client {
	t.Helper()
	s := server.New(memory.New())
	s.AllowInsecureAuth = true
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(ln)
	t.Cleanup(func() { s.Close() })

	c, err := client.Dial(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Login("username", "password"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Logout() })
	return c
}

// lastUID is the highest UID currently in INBOX.
func lastUID(t *testing.T, c *client.Client) uint32 {
	t.Helper()
	st, err := c.Select("INBOX", true)
	if err != nil {
		t.Fatal(err)
	}
	return st.UidNext - 1
}

func appendMsg(t *testing.T, c *client.Client, raw string) {
	t.Helper()
	if err := c.Append("INBOX", nil, time.Now(), strings.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
}

func TestFetchNewIngestsAttachmentsAndAdvancesCursor(t *testing.T) {
	c := startServer(t)
	seed := lastUID(t, c)
	appendMsg(t, c, message("NF-e 4521", map[string][]byte{
		"NF 4521.pdf":   fakePDF(),
		"planilha.docx": bytes.Repeat([]byte("PK"), 200),
	}, true))

	ing := &fakeIngester{}
	p := &Poller{Ingester: ing, MaxBytes: 1 << 20}
	mb := store.Mailbox{ID: "11111111-1111-1111-1111-111111111111", Name: "teste", Folder: "INBOX"}

	res, cursor, validity, err := p.fetchNew(context.Background(), c, mb)
	if err != nil {
		t.Fatal(err)
	}
	// The memory backend seeds one plain-text message, plus ours.
	if res.Messages != 2 || res.New != 1 || res.Skipped != 1 {
		t.Fatalf("unexpected result %+v", res)
	}
	if len(ing.files) != 1 {
		t.Fatalf("want 1 ingested file, got %d", len(ing.files))
	}
	f := ing.files[0]
	if f.Name != "NF 4521.pdf" || f.Source != "email" || f.EmailSubject != "NF-e 4521" ||
		!strings.Contains(f.EmailFrom, "nf@fornecedor.com.br") || f.MailboxID != mb.ID {
		t.Errorf("unexpected file metadata: %+v", f)
	}
	if cursor != seed+1 || validity == 0 {
		t.Errorf("cursor=%d validity=%d", cursor, validity)
	}

	// Next sync from the saved cursor sees nothing new...
	mb.LastUID, mb.UIDValidity = cursor, validity
	res, cursor2, _, err := p.fetchNew(context.Background(), c, mb)
	if err != nil || res.Messages != 0 || cursor2 != cursor {
		t.Fatalf("second sync: res=%+v cursor=%d err=%v", res, cursor2, err)
	}

	// ...until another message arrives.
	appendMsg(t, c, message("Boleto dezembro", map[string][]byte{"boleto.pdf": append(fakePDF(), '1')}, false))
	res, cursor3, _, err := p.fetchNew(context.Background(), c, mb)
	if err != nil || res.New != 1 || cursor3 != seed+2 {
		t.Fatalf("third sync: res=%+v cursor=%d err=%v", res, cursor3, err)
	}
}

func TestFetchNewKeepsCursorOnFailure(t *testing.T) {
	c := startServer(t)
	seed := lastUID(t, c)
	appendMsg(t, c, message("NF", map[string][]byte{"nf.pdf": fakePDF()}, false))

	p := &Poller{Ingester: &fakeIngester{fail: true}, MaxBytes: 1 << 20}
	mb := store.Mailbox{Name: "teste", Folder: "INBOX"}
	_, cursor, _, err := p.fetchNew(context.Background(), c, mb)
	if err == nil {
		t.Fatal("expected error")
	}
	// The seeded message (no attachments) is done; ours failed and must be retried.
	if cursor != seed {
		t.Errorf("cursor = %d, want %d", cursor, seed)
	}
}

func TestXOAUTH2InitialResponse(t *testing.T) {
	mech, ir, err := (&xoauth2{user: "a@b.com", token: "tok"}).Start()
	if err != nil || mech != "XOAUTH2" || string(ir) != "user=a@b.com\x01auth=Bearer tok\x01\x01" {
		t.Fatalf("got %q %q %v", mech, ir, err)
	}
}
