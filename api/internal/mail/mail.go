// Package mail polls IMAP mailboxes (Gmail, Outlook/Microsoft 365, any IMAP
// server) and hands their attachments to the ingester.
package mail

import (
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

const maxMessagesPerSync = 200

// Ingester is the part of ingest.Ingester the poller needs (an interface for tests).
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

// Sync fetches messages newer than the stored UID cursor. A Redis lock keeps
// the worker's ticker and a manual "sync now" from running at the same time.
func (p *Poller) Sync(ctx context.Context, mailboxID string) (SyncResult, error) {
	release, ok, err := p.Queue.Lock(ctx, "mailbox:"+mailboxID, 15*time.Minute)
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

// fetchNew ingests attachments from messages above the mailbox's UID cursor and
// returns the new cursor: the highest UID fully handled. It never touches the database.
func (p *Poller) fetchNew(ctx context.Context, c *client.Client, mb store.Mailbox) (res SyncResult, cursor, validity uint32, err error) {
	status, err := c.Select(mb.Folder, true)
	if err != nil {
		return res, mb.LastUID, mb.UIDValidity, fmt.Errorf("select %s: %w", mb.Folder, err)
	}
	lastUID := mb.LastUID
	if mb.UIDValidity != 0 && status.UidValidity != mb.UIDValidity {
		slog.Warn("UIDVALIDITY changed, rescanning folder", "mailbox", mb.Name)
		lastUID = 0
	}

	criteria := imap.NewSearchCriteria()
	since := new(imap.SeqSet)
	since.AddRange(lastUID+1, 0)
	criteria.Uid = since
	if lastUID == 0 {
		// First sync: only look back 30 days rather than the whole mailbox.
		criteria.Since = time.Now().AddDate(0, 0, -30)
	}
	uids, err := c.UidSearch(criteria)
	if err != nil {
		return res, lastUID, status.UidValidity, fmt.Errorf("search: %w", err)
	}
	var todo []uint32
	for _, u := range uids {
		if u > lastUID { // "n:*" always matches the newest message, even if older than n
			todo = append(todo, u)
		}
	}
	slices.Sort(todo)
	if len(todo) > maxMessagesPerSync {
		todo = todo[:maxMessagesPerSync] // oldest first; the rest come next tick
	}
	if len(todo) == 0 {
		return res, lastUID, status.UidValidity, nil
	}

	set := new(imap.SeqSet)
	set.AddNum(todo...)
	section := &imap.BodySectionName{Peek: true}
	msgs := make(chan *imap.Message, 10)
	done := make(chan error, 1)
	go func() { done <- c.UidFetch(set, []imap.FetchItem{section.FetchItem(), imap.FetchUid}, msgs) }()

	// Advance the cursor only over a contiguous run of handled messages, so a
	// failure mid-batch is retried next time instead of skipped.
	handled := map[uint32]bool{}
	var handleErr error
	for m := range msgs {
		if handleErr != nil {
			continue // drain
		}
		if body := m.GetBody(section); body != nil {
			res.Messages++
			if err := p.handleMessage(ctx, mb, body, &res); err != nil {
				handleErr = err
				continue
			}
		}
		handled[m.Uid] = true
	}
	cursor = lastUID
	for _, u := range todo {
		if !handled[u] {
			break
		}
		cursor = u
	}
	if err := <-done; err != nil {
		return res, cursor, status.UidValidity, fmt.Errorf("fetch: %w", err)
	}
	return res, cursor, status.UidValidity, handleErr
}

func (p *Poller) handleMessage(ctx context.Context, mb store.Mailbox, body io.Reader, res *SyncResult) error {
	mr, err := gomail.CreateReader(body)
	if err != nil {
		slog.Warn("unparseable message", "mailbox", mb.Name, "err", err)
		return nil
	}
	defer mr.Close()
	h := mr.Header
	subject, _ := h.Subject()
	messageID, _ := h.MessageID()
	date, _ := h.Date()
	from := ""
	if addrs, _ := h.AddressList("From"); len(addrs) > 0 {
		from = addrs[0].String()
	}

	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			slog.Warn("bad message part", "mailbox", mb.Name, "subject", subject, "err", err)
			break
		}
		var filename, ctype string
		switch ph := part.Header.(type) {
		case *gomail.AttachmentHeader:
			filename, _ = ph.Filename()
			ctype, _, _ = ph.ContentType()
		case *gomail.InlineHeader:
			// Inline PDFs are real documents; inline images are usually logos.
			ctype, _, _ = ph.ContentType()
			if ctype != "application/pdf" {
				continue
			}
			_, params, _ := ph.ContentDisposition()
			filename = params["filename"]
			if filename == "" {
				_, cparams, _ := ph.ContentType()
				filename = cparams["name"]
			}
		default:
			continue
		}
		data, err := io.ReadAll(io.LimitReader(part.Body, int64(p.MaxBytes)+1))
		if err != nil {
			return fmt.Errorf("read attachment: %w", err)
		}
		res.Attachments++
		if len(data) > p.MaxBytes || len(data) < 200 {
			res.Skipped++
			continue
		}
		out, err := p.Ingester.Ingest(ctx, ingest.File{
			Name: filename, Data: data, DeclaredType: ctype, Source: "email", MailboxID: mb.ID,
			MessageID: messageID, EmailFrom: from, EmailSubject: subject, ReceivedAt: date,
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
	return nil
}

func (p *Poller) connect(ctx context.Context, mb store.Mailbox) (*client.Client, error) {
	raw, err := p.Secrets.Open(mb.Credentials)
	if err != nil {
		return nil, fmt.Errorf("decrypt credentials: %w", err)
	}
	var cred Credentials
	if err := json.Unmarshal(raw, &cred); err != nil {
		return nil, fmt.Errorf("parse credentials: %w", err)
	}

	dialer := client.DialTLS
	c, err := dialer(fmt.Sprintf("%s:%d", mb.Host, mb.Port), nil)
	if err != nil {
		return nil, fmt.Errorf("connect %s: %w", mb.Host, err)
	}
	c.Timeout = 2 * time.Minute

	switch mb.AuthType {
	case "oauth2":
		token, err := accessToken(ctx, mb.Provider, cred)
		if err != nil {
			c.Logout()
			return nil, err
		}
		err = c.Authenticate(&xoauth2{user: mb.Username, token: token})
		if err != nil {
			c.Logout()
			return nil, fmt.Errorf("XOAUTH2 login: %w", err)
		}
	default:
		if err := c.Login(mb.Username, cred.Password); err != nil {
			c.Logout()
			return nil, fmt.Errorf("login: %w", err)
		}
	}
	return c, nil
}

// accessToken trades the stored refresh token for a fresh access token.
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
