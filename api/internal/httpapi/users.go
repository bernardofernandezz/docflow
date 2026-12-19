package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"docflow/internal/auth"
	"docflow/internal/store"
)

func validRole(r string) bool { return r == store.RoleAdmin || r == store.RoleMember }

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.Store.ListUsers(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": users})
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var in struct {
		credentials
		Role string `json:"role"`
	}
	if !decodeJSON(w, r, maxAuthBody, &in) {
		return
	}
	in.Email = store.NormalizeEmail(in.Email)
	switch {
	case strings.TrimSpace(in.Name) == "" || !validEmail(in.Email):
		writeError(w, http.StatusBadRequest, "Informe nome e um e-mail válido.")
		return
	case !validRole(in.Role):
		writeError(w, http.StatusBadRequest, "Perfil deve ser admin ou member.")
		return
	case auth.ValidatePassword(in.Password) != nil:
		writeError(w, http.StatusBadRequest, passwordLengthMsg("A senha inicial"))
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		s.fail(w, err)
		return
	}
	u, err := s.Store.CreateUser(r.Context(), store.NewUser{Email: in.Email, Name: in.Name, Role: in.Role, PasswordHash: hash})
	if errors.Is(err, store.ErrDuplicate) {
		writeError(w, http.StatusConflict, "Já existe um usuário com este e-mail.")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.audit(r, store.Audit{Event: store.EventUserCreated, Details: map[string]any{"email": u.Email, "perfil": u.Role}})
	writeJSON(w, http.StatusCreated, u)
}

type userUpdateInput struct {
	Name     *string `json:"name"`
	Role     *string `json:"role"`
	Active   *bool   `json:"active"`
	Password *string `json:"password"`
}

func (in userUpdateInput) validationError() string {
	switch {
	case in.Role != nil && !validRole(*in.Role):
		return "Perfil deve ser admin ou member."
	case in.Name != nil && strings.TrimSpace(*in.Name) == "":
		return "O nome não pode ficar vazio."
	case in.Password != nil && auth.ValidatePassword(*in.Password) != nil:
		return passwordLengthMsg("A senha")
	}
	return ""
}

func (in userUpdateInput) changesProfile() bool {
	return in.Name != nil || in.Role != nil || in.Active != nil
}

func (in userUpdateInput) removesAdminAccess() bool {
	deactivates := in.Active != nil && !*in.Active
	demotes := in.Role != nil && *in.Role != store.RoleAdmin
	return deactivates || demotes
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in userUpdateInput
	if !decodeJSON(w, r, maxAuthBody, &in) {
		return
	}
	if msg := in.validationError(); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	me := current(r)
	editingSelf := me != nil && me.User.ID == id
	if editingSelf && in.removesAdminAccess() {
		writeError(w, http.StatusConflict, "Você não pode remover o próprio acesso de administrador. Peça a outro administrador.")
		return
	}

	u, err := s.Store.GetUser(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if in.changesProfile() {
		if u, err = s.updateProfile(r, id, in); err != nil {
			if errors.Is(err, store.ErrLastAdmin) {
				writeError(w, http.StatusConflict, "O DocFlow precisa de pelo menos um administrador ativo.")
			} else {
				s.fail(w, err)
			}
			return
		}
	}
	if in.Password != nil {
		// Resetting signs the user out everywhere. When admins reset their own
		// password, they keep the session they are using right now.
		keepSession := ""
		if editingSelf {
			keepSession = me.Session.ID
		}
		if err := s.resetPassword(r, u, *in.Password, keepSession); err != nil {
			s.fail(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) updateProfile(r *http.Request, id string, in userUpdateInput) (store.User, error) {
	u, err := s.Store.UpdateUser(r.Context(), id, store.UserUpdate{Name: in.Name, Role: in.Role, Active: in.Active})
	if err != nil {
		return u, err
	}
	changes := map[string]any{"email": u.Email}
	if in.Name != nil {
		changes["nome"] = u.Name
	}
	if in.Role != nil {
		changes["perfil"] = u.Role
	}
	if in.Active != nil {
		changes["ativo"] = u.Active
	}
	s.audit(r, store.Audit{Event: store.EventUserUpdated, Details: changes})
	return u, nil
}

func (s *Server) resetPassword(r *http.Request, u store.User, password, keepSession string) error {
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	if err := s.Store.SetPassword(r.Context(), u.ID, hash, keepSession); err != nil {
		return err
	}
	s.audit(r, store.Audit{Event: store.EventPasswordReset, Details: map[string]any{"email": u.Email}})
	return nil
}
