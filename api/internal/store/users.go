package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	RoleAdmin  = "admin"
	RoleMember = "member"
)

var (
	ErrSetupDone = errors.New("an administrator already exists")
	ErrLastAdmin = errors.New("cannot remove the last active administrator")
)

type User struct {
	ID           string     `json:"id"`
	Email        string     `json:"email"`
	Name         string     `json:"name"`
	Role         string     `json:"role"`
	Active       bool       `json:"active"`
	CreatedAt    time.Time  `json:"created_at"`
	LastLoginAt  *time.Time `json:"last_login_at,omitempty"`
	PasswordHash string     `json:"-"`
}

const userColumns = `u.id::text, u.email, u.name, u.role, u.active, u.created_at, u.last_login_at, u.password_hash`

func scanUser(row pgx.Row, extra ...any) (User, error) {
	var u User
	dest := append([]any{&u.ID, &u.Email, &u.Name, &u.Role, &u.Active, &u.CreatedAt, &u.LastLoginAt, &u.PasswordHash}, extra...)
	err := row.Scan(dest...)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

func NormalizeEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&n)
	return n, err
}

type NewUser struct {
	Email        string
	Name         string
	Role         string
	PasswordHash string
}

func (s *Store) CreateUser(ctx context.Context, n NewUser) (User, error) {
	u, err := scanUser(s.pool.QueryRow(ctx, `INSERT INTO users (email, name, role, password_hash)
		VALUES ($1, $2, $3, $4) RETURNING `+strings.ReplaceAll(userColumns, "u.", ""),
		NormalizeEmail(n.Email), strings.TrimSpace(n.Name), n.Role, n.PasswordHash))
	if isUniqueViolation(err) {
		return u, ErrDuplicate
	}
	return u, err
}

// CreateFirstAdmin creates the initial administrator only while the users
// table is empty. The advisory lock serialises concurrent setup requests.
func (s *Store) CreateFirstAdmin(ctx context.Context, n NewUser) (User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(727275)`); err != nil {
		return User{}, err
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users)`).Scan(&exists); err != nil {
		return User{}, err
	}
	if exists {
		return User{}, ErrSetupDone
	}
	u, err := scanUser(tx.QueryRow(ctx, `INSERT INTO users (email, name, role, password_hash)
		VALUES ($1, $2, 'admin', $3) RETURNING `+strings.ReplaceAll(userColumns, "u.", ""),
		NormalizeEmail(n.Email), strings.TrimSpace(n.Name), n.PasswordHash))
	if err != nil {
		return u, err
	}
	return u, tx.Commit(ctx)
}

func (s *Store) GetUser(ctx context.Context, id string) (User, error) {
	return scanUser(s.pool.QueryRow(ctx, `SELECT `+userColumns+` FROM users u WHERE u.id = $1`, id))
}

func (s *Store) GetUserByEmail(ctx context.Context, email string) (User, error) {
	return scanUser(s.pool.QueryRow(ctx, `SELECT `+userColumns+` FROM users u WHERE lower(u.email) = $1`, NormalizeEmail(email)))
}

func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+userColumns+` FROM users u ORDER BY u.active DESC, lower(u.name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

type UserUpdate struct {
	Name   *string
	Role   *string
	Active *bool
}

// UpdateUser applies the given changes. It refuses to leave the system
// without an active administrator, and ends the sessions of a deactivated user.
func (s *Store) UpdateUser(ctx context.Context, id string, up UserUpdate) (User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(727276)`); err != nil {
		return User{}, err
	}
	u, err := scanUser(tx.QueryRow(ctx, `SELECT `+userColumns+` FROM users u WHERE u.id = $1`, id))
	if err != nil {
		return u, err
	}
	if up.Name != nil {
		u.Name = strings.TrimSpace(*up.Name)
	}
	if up.Role != nil {
		u.Role = *up.Role
	}
	if up.Active != nil {
		u.Active = *up.Active
	}
	if u.Role != RoleAdmin || !u.Active {
		var others int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM users WHERE role = 'admin' AND active AND id <> $1`, id).Scan(&others); err != nil {
			return u, err
		}
		if others == 0 {
			return u, ErrLastAdmin
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET name = $2, role = $3, active = $4 WHERE id = $1`, id, u.Name, u.Role, u.Active); err != nil {
		return u, err
	}
	if !u.Active {
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, id); err != nil {
			return u, err
		}
	}
	return u, tx.Commit(ctx)
}

// SetPassword stores a new hash and ends every session of the user except keepSession.
func (s *Store) SetPassword(ctx context.Context, id, hash, keepSession string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, id, hash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1 AND id <> $2`, id, keepSession); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Sessions ------------------------------------------------------------------

type Session struct {
	ID          string     `json:"-"`
	UserID      string     `json:"-"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	LastSeenAt  time.Time  `json:"last_seen_at"`
	PrevLoginAt *time.Time `json:"prev_login_at,omitempty"`
}

// StartSession records a login: it stores the session, remembers the user's
// previous login for display, and stamps the new one.
func (s *Store) StartSession(ctx context.Context, id, userID string, ttl time.Duration, ip, userAgent string) (Session, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback(ctx)
	var prev *time.Time
	if err := tx.QueryRow(ctx, `SELECT last_login_at FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&prev); err != nil {
		return Session{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET last_login_at = now() WHERE id = $1`, userID); err != nil {
		return Session{}, err
	}
	if len(userAgent) > 300 {
		userAgent = userAgent[:300]
	}
	sess := Session{ID: id, UserID: userID, PrevLoginAt: prev}
	err = tx.QueryRow(ctx, `INSERT INTO sessions (id, user_id, expires_at, prev_login_at, ip, user_agent)
		VALUES ($1, $2, now() + $3::interval, $4, $5, $6) RETURNING created_at, expires_at, last_seen_at`,
		id, userID, ttl.String(), prev, ip, userAgent).Scan(&sess.CreatedAt, &sess.ExpiresAt, &sess.LastSeenAt)
	if err != nil {
		return sess, err
	}
	// Opportunistic cleanup keeps the table small without a separate job.
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE expires_at < now()`); err != nil {
		return sess, err
	}
	return sess, tx.Commit(ctx)
}

// GetSession returns a live session and its (active) user.
func (s *Store) GetSession(ctx context.Context, id string) (Session, User, error) {
	var sess Session
	u, err := scanUser(s.pool.QueryRow(ctx, `SELECT `+userColumns+`, s.id, s.user_id::text, s.created_at, s.expires_at, s.last_seen_at, s.prev_login_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.id = $1 AND s.expires_at > now() AND u.active`, id),
		&sess.ID, &sess.UserID, &sess.CreatedAt, &sess.ExpiresAt, &sess.LastSeenAt, &sess.PrevLoginAt)
	return sess, u, err
}

func (s *Store) TouchSession(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `UPDATE sessions SET last_seen_at = now() WHERE id = $1`, id)
	return err
}

func (s *Store) DeleteSession(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE id = $1`, id)
	return err
}

func (s *Store) DeleteUserSessions(ctx context.Context, userID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, userID)
	return err
}
