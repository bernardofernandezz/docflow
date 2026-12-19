package httpapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"docflow/internal/mail"
	"docflow/internal/store"
)

const manualSyncTimeout = 5 * time.Minute

func (s *Server) listMailboxes(w http.ResponseWriter, r *http.Request) {
	boxes, err := s.Store.ListMailboxes(r.Context(), false)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": boxes})
}

type mailboxInput struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	AuthType string `json:"auth_type"`
	Folder   string `json:"folder"`
	mail.Credentials
}

func (in *mailboxInput) fillDefaults(provider mail.ProviderDefaults) {
	in.Host = cmp.Or(in.Host, provider.Host)
	in.Port = cmp.Or(in.Port, provider.Port)
	in.Folder = cmp.Or(in.Folder, "INBOX")
	in.AuthType = cmp.Or(in.AuthType, "password")
	in.Name = cmp.Or(in.Name, in.Username)
}

func (in *mailboxInput) validationError() string {
	switch {
	case in.Host == "" || in.Username == "":
		return "host e username são obrigatórios"
	case in.AuthType == "password" && in.Password == "":
		return "informe a senha (ou senha de app)"
	case in.AuthType == "oauth2" && (in.ClientID == "" || in.RefreshToken == ""):
		return "oauth2 exige client_id e refresh_token"
	case in.AuthType != "password" && in.AuthType != "oauth2":
		return "auth_type deve ser password ou oauth2"
	}
	return ""
}

func (s *Server) createMailbox(w http.ResponseWriter, r *http.Request) {
	var in mailboxInput
	if !decodeJSON(w, r, 64<<10, &in) {
		return
	}
	provider, ok := mail.Providers[in.Provider]
	if !ok {
		writeError(w, http.StatusBadRequest, "provider deve ser gmail, outlook ou imap")
		return
	}
	in.fillDefaults(provider)
	if msg := in.validationError(); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	credentials, _ := json.Marshal(in.Credentials)
	sealed, err := s.Secrets.Seal(credentials)
	if err != nil {
		s.fail(w, err)
		return
	}
	mb, err := s.Store.CreateMailbox(r.Context(), store.Mailbox{
		Name: in.Name, Provider: in.Provider, Host: in.Host, Port: in.Port, Username: in.Username,
		AuthType: in.AuthType, Credentials: sealed, Folder: in.Folder, Enabled: true,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, store.Audit{MailboxID: mb.ID, Event: store.EventMailboxCreated,
		Details: map[string]any{"mailbox": mb.Name, "provider": mb.Provider, "username": mb.Username}})
	writeJSON(w, http.StatusCreated, mb)
}

func (s *Server) updateMailbox(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&in)
	if err != nil || in.Enabled == nil {
		writeError(w, http.StatusBadRequest, `envie {"enabled": true|false}`)
		return
	}
	if err := s.Store.SetMailboxEnabled(r.Context(), id, *in.Enabled); err != nil {
		s.fail(w, err)
		return
	}
	mb, err := s.Store.GetMailbox(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, store.Audit{MailboxID: mb.ID, Event: store.EventMailboxUpdated,
		Details: map[string]any{"mailbox": mb.Name, "ativa": mb.Enabled}})
	writeJSON(w, http.StatusOK, mb)
}

func (s *Server) deleteMailbox(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	mb, err := s.Store.GetMailbox(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.Store.DeleteMailbox(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, store.Audit{Event: store.EventMailboxDeleted,
		Details: map[string]any{"mailbox": mb.Name, "username": mb.Username}})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) syncMailbox(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), manualSyncTimeout)
	defer cancel()
	res, err := s.Poller.Sync(ctx, r.PathValue("id"))
	switch {
	case errors.Is(err, mail.ErrBusy):
		writeError(w, http.StatusConflict, "sincronização já em andamento")
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "caixa de e-mail não encontrada")
	case err != nil:
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "result": res})
	default:
		writeJSON(w, http.StatusOK, res)
	}
}
