// Package mail polls IMAP mailboxes (Gmail, Outlook/Microsoft 365, any IMAP
// server) and hands their attachments to the ingester.
package mail

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"
	_ "github.com/emersion/go-message/charset" // decode non-UTF-8 headers and names
	gomail "github.com/emersion/go-message/mail"
	"golang.org/x/oauth2"

	"docflow/internal/ingest"
	"docflow/internal/queue"
	"docflow/internal/secrets"
	"docflow/internal/store"
)

// Credentials is the JSON stored (encrypted) per mailbox.
type Credentials struct {
	Password     string `json:"password,omitempty"`
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	TokenURL     string `json:"token_url,omitempty"`
}

type ProviderDefaults struct {
	Host     string
	Port     int
	TokenURL string
	Scopes   []string
}

var Providers = map[string]ProviderDefaults{
	"gmail": {
		Host: "imap.gmail.com", Port: 993,
		TokenURL: "https://oauth2.googleapis.com/token",
		Scopes:   []string{"https://mail.google.com/"},
	},
	"outlook": {
		Host: "outlook.office365.com", Port: 993,
		TokenURL: "https://login.microsoftonline.com/common/oauth2/v2.0/token",
		Scopes:   []string{"https://outlook.office.com/IMAP.AccessAsUser.All", "offline_access"},
	},
	"imap": {Port: 993},
}

const (
	maxMessagesPerSync = 200
	firstSyncDays      = 30
	minAttachmentBytes = 200
	imapTimeout        = 2 * time.Minute
	syncLockTTL        = 15 * time.Minute
)

// Ingester is the part of ingest.Ingester the poller needs, so tests can fake it.
type Ingester interface {
	Ingest(ctx context.Context, f ingest.File) (ingest.Outcome, error)
}

type Poller struct {
	Store    *store.Store
	Ingester Ingester
	Queue    *queue.Queue
	Secrets  *secrets.Box
	MaxBytes int
}

// Run syncs every enabled mailbox on each tick until ctx ends.
func (p *Poller) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		boxes, err := p.Store.ListMailboxes(ctx, true)
		if err != nil {
			slog.Error("list mailboxes", "err", err)
		}
		for _, mb := range boxes {
			if _, err := p.Sync(ctx, mb.ID); err != nil && !errors.Is(err, ErrBusy) {
				slog.Warn("mailbox sync", "mailbox", mb.Name, "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

var ErrBusy = errors.New("mailbox sync already running")

type SyncResult struct {
	Messages    int `json:"messages"`
	Attachments int `json:"attachments"`
	New         int `json:"new"`
	Duplicates  int `json:"duplicates"`
	Skipped     int `json:"skipped"`
}

// Sync fetches the messages newer than the stored UID cursor. A Redis lock stops
// the worker's timer and a manual "Sincronizar agora" from running at once.
func (p *Poller) Sync(ctx context.Context, mailboxID string) (SyncResult, error) {
	release, ok, err := p.Queue.Lock(ctx, "mailbox:"+mailboxID, syncLockTTL)
	if err != nil {
		return SyncResult{}, err
	}
	if !ok {
		return SyncResult{}, ErrBusy
	}
	defer release()

	mb, err := p.Store.GetMailbox(ctx, mailboxID)
	if err != nil {
		return SyncResult{}, err
	}
	res, err := p.sync(ctx, mb)
	msg := ""
	if err != nil {
		msg = err.Error()
		_ = p.Store.Record(ctx, store.Audit{MailboxID: mb.ID, Event: store.EventMailboxError,
			Details: map[string]any{"mailbox": mb.Name, "error": msg}})
	} else if res.Messages > 0 {
		_ = p.Store.Record(ctx, store.Audit{MailboxID: mb.ID, Event: store.EventMailboxSynced,
			Details: map[string]any{"mailbox": mb.Name, "messages": res.Messages, "new": res.New,
				"duplicates": res.Duplicates, "skipped": res.Skipped}})
	}
	_ = p.Store.SetMailboxSyncResult(ctx, mb.ID, msg)
	return res, err
}

func (p *Poller) sync(ctx context.Context, mb store.Mailbox) (SyncResult, error) {
	c, err := p.connect(ctx, mb)
	if err != nil {
		return SyncResult{}, err
	}
	defer c.Logout()
	res, cursor, validity, err := p.fetchNew(ctx, c, mb)
	if serr := p.Store.SaveMailboxCursor(ctx, mb.ID, cursor, validity); serr != nil && err == nil {
		err = serr
	}
	return res, err
}

// fetchNew never touches the database: the caller saves the returned cursor.
func (p *Poller) fetchNew(ctx context.Context, c *client.Client, mb store.Mailbox) (res SyncResult, cursor, validity uint32, err error) {
	status, err := c.Select(mb.Folder, true)
	if err != nil {
		return res, mb.LastUID, mb.UIDValidity, fmt.Errorf("select %s: %w", mb.Folder, err)
	}
	validity = status.UidValidity
	lastUID := mb.LastUID
	if mb.UIDValidity != 0 && validity != mb.UIDValidity {
		slog.Warn("UIDVALIDITY changed, rescanning folder", "mailbox", mb.Name)
		lastUID = 0
	}

	todo, err := uidsAfter(c, lastUID)
	if err != nil {
		return res, lastUID, validity, fmt.Errorf("search: %w", err)
	}
	if len(todo) == 0 {
		return res, lastUID, validity, nil
	}

	handled, handleErr, fetchErr := p.ingestMessages(ctx, c, mb, todo, &res)
	cursor = lastFullyHandled(todo, handled, lastUID)
	if fetchErr != nil {
		return res, cursor, validity, fmt.Errorf("fetch: %w", fetchErr)
	}
	return res, cursor, validity, handleErr
}

func uidsAfter(c *client.Client, lastUID uint32) ([]uint32, error) {
	criteria := imap.NewSearchCriteria()
	criteria.Uid = new(imap.SeqSet)
	criteria.Uid.AddRange(lastUID+1, 0)
	if lastUID == 0 {
		criteria.Since = time.Now().AddDate(0, 0, -firstSyncDays)
	}
	uids, err := c.UidSearch(criteria)
	if err != nil {
		return nil, err
	}
	// "n:*" always matches the newest message, even when its UID is below n.
	uids = slices.DeleteFunc(uids, func(u uint32) bool { return u <= lastUID })
	slices.Sort(uids)
	if len(uids) > maxMessagesPerSync {
		uids = uids[:maxMessagesPerSync]
	}
	return uids, nil
}

// After the first failure ingestMessages stops ingesting, but it must keep
// reading so the IMAP fetch can finish.
func (p *Poller) ingestMessages(ctx context.Context, c *client.Client, mb store.Mailbox, uids []uint32, res *SyncResult) (handled map[uint32]bool, handleErr, fetchErr error) {
	set := new(imap.SeqSet)
	set.AddNum(uids...)
	section := &imap.BodySectionName{Peek: true}
	msgs := make(chan *imap.Message, 10)
	done := make(chan error, 1)
	go func() { done <- c.UidFetch(set, []imap.FetchItem{section.FetchItem(), imap.FetchUid}, msgs) }()

	handled = map[uint32]bool{}
	for m := range msgs {
		if handleErr != nil {
			continue
		}
		if body := m.GetBody(section); body != nil {
			res.Messages++
			if handleErr = p.handleMessage(ctx, mb, body, res); handleErr != nil {
				continue
			}
		}
		handled[m.Uid] = true
	}
	return handled, handleErr, <-done
}

// lastFullyHandled advances the cursor only over an unbroken run of handled
// UIDs, so a message that failed mid-batch is tried again next time.
func lastFullyHandled(uids []uint32, handled map[uint32]bool, start uint32) uint32 {
	cursor := start
	for _, u := range uids {
		if !handled[u] {
			break
		}
		cursor = u
	}
	return cursor
}

type envelope struct {
	subject, messageID, from string
	date                     time.Time
}

func readEnvelope(h gomail.Header) envelope {
	var e envelope
	e.subject, _ = h.Subject()
	e.messageID, _ = h.MessageID()
	e.date, _ = h.Date()
	if addrs, _ := h.AddressList("From"); len(addrs) > 0 {
		e.from = addrs[0].String()
	}
	return e
}

func (p *Poller) handleMessage(ctx context.Context, mb store.Mailbox, body io.Reader, res *SyncResult) error {
	mr, err := gomail.CreateReader(body)
	if err != nil {
		slog.Warn("unparseable message", "mailbox", mb.Name, "err", err)
		return nil
	}
	defer mr.Close()
	env := readEnvelope(mr.Header)

	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			slog.Warn("bad message part", "mailbox", mb.Name, "subject", env.subject, "err", err)
			return nil
		}
		filename, ctype, ok := attachment(part)
		if !ok {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(part.Body, int64(p.MaxBytes)+1))
		if err != nil {
			return fmt.Errorf("read attachment: %w", err)
		}
		res.Attachments++
		if len(data) > p.MaxBytes || len(data) < minAttachmentBytes {
			res.Skipped++
			continue
		}
		out, err := p.Ingester.Ingest(ctx, ingest.File{
			Name: filename, Data: data, DeclaredType: ctype, Source: "email", MailboxID: mb.ID,
			MessageID: env.messageID, EmailFrom: env.from, EmailSubject: env.subject, ReceivedAt: env.date,
			Actor: "mailbox:" + mb.Name,
		})
		switch {
		case errors.Is(err, ingest.ErrUnsupported):
			res.Skipped++
		case err != nil:
			return err
		case out.Duplicate:
			res.Duplicates++
		default:
			res.New++
		}
	}
}

// Inline PDFs are documents; inline images are usually logos and signatures.
func attachment(part *gomail.Part) (filename, ctype string, ok bool) {
	switch h := part.Header.(type) {
	case *gomail.AttachmentHeader:
		filename, _ = h.Filename()
		ctype, _, _ = h.ContentType()
		return filename, ctype, true
	case *gomail.InlineHeader:
		inlineType, typeParams, _ := h.ContentType()
		if inlineType != "application/pdf" {
			return "", "", false
		}
		_, dispParams, _ := h.ContentDisposition()
		return cmp.Or(dispParams["filename"], typeParams["name"]), inlineType, true
	}
	return "", "", false
}

func (p *Poller) connect(ctx context.Context, mb store.Mailbox) (*client.Client, error) {
	cred, err := p.credentials(mb)
	if err != nil {
		return nil, err
	}
	c, err := client.DialTLS(fmt.Sprintf("%s:%d", mb.Host, mb.Port), nil)
	if err != nil {
		return nil, fmt.Errorf("connect %s: %w", mb.Host, err)
	}
	c.Timeout = imapTimeout
	if err := authenticate(ctx, c, mb, cred); err != nil {
		c.Logout()
		return nil, err
	}
	return c, nil
}

func (p *Poller) credentials(mb store.Mailbox) (Credentials, error) {
	var cred Credentials
	raw, err := p.Secrets.Open(mb.Credentials)
	if err != nil {
		return cred, fmt.Errorf("decrypt credentials: %w", err)
	}
	if err := json.Unmarshal(raw, &cred); err != nil {
		return cred, fmt.Errorf("parse credentials: %w", err)
	}
	return cred, nil
}

func authenticate(ctx context.Context, c *client.Client, mb store.Mailbox, cred Credentials) error {
	if mb.AuthType != "oauth2" {
		if err := c.Login(mb.Username, cred.Password); err != nil {
			return fmt.Errorf("login: %w", err)
		}
		return nil
	}
	token, err := accessToken(ctx, mb.Provider, cred)
	if err != nil {
		return err
	}
	if err := c.Authenticate(&xoauth2{user: mb.Username, token: token}); err != nil {
		return fmt.Errorf("XOAUTH2 login: %w", err)
	}
	return nil
}

func accessToken(ctx context.Context, provider string, cred Credentials) (string, error) {
	if cred.RefreshToken == "" || cred.ClientID == "" {
		return "", errors.New("oauth2 mailbox needs client_id and refresh_token")
	}
	def := Providers[provider]
	tokenURL := cred.TokenURL
	if tokenURL == "" {
		tokenURL = def.TokenURL
	}
	if tokenURL == "" {
		return "", errors.New("oauth2 mailbox needs token_url for generic IMAP")
	}
	cfg := oauth2.Config{
		ClientID: cred.ClientID, ClientSecret: cred.ClientSecret, Scopes: def.Scopes,
		Endpoint: oauth2.Endpoint{TokenURL: tokenURL},
	}
	tok, err := cfg.TokenSource(ctx, &oauth2.Token{RefreshToken: cred.RefreshToken}).Token()
	if err != nil {
		return "", fmt.Errorf("refresh oauth2 token: %w", err)
	}
	return tok.AccessToken, nil
}

// xoauth2 implements the SASL XOAUTH2 mechanism used by Gmail and Microsoft 365.
type xoauth2 struct{ user, token string }

func (a *xoauth2) Start() (string, []byte, error) {
	return "XOAUTH2", []byte("user=" + a.user + "\x01auth=Bearer " + a.token + "\x01\x01"), nil
}

// Next answers the server's JSON error challenge with an empty response so it
// returns a proper NO with the reason.
func (a *xoauth2) Next(challenge []byte) ([]byte, error) {
	if len(challenge) > 0 {
		slog.Debug("xoauth2 challenge", "body", strings.TrimSpace(string(challenge)))
	}
	return []byte{}, nil
}
