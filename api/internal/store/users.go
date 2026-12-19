package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	RoleAdmin  = "admin"
	RoleMember = "member"
)

// Advisory lock keys that serialise user changes which must see a consistent users table.
const (
	lockFirstAdmin = 727275
	lockUserUpdate = 727276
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

var userColumnsUnaliased = strings.ReplaceAll(userColumns, "u.", "")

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

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func insertUser(ctx context.Context, q querier, n NewUser) (User, error) {
	u, err := scanUser(q.QueryRow(ctx, `INSERT INTO users (email, name, role, password_hash)
		VALUES ($1, $2, $3, $4) RETURNING `+userColumnsUnaliased,
		NormalizeEmail(n.Email), strings.TrimSpace(n.Name), n.Role, n.PasswordHash))
	if isUniqueViolation(err) {
		return u, ErrDuplicate
	}
	return u, err
}

func (s *Store) CreateUser(ctx context.Context, n NewUser) (User, error) {
	return insertUser(ctx, s.pool, n)
}

func (s *Store) CreateFirstAdmin(ctx context.Context, n NewUser) (User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, lockFirstAdmin); err != nil {
		return User{}, err
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users)`).Scan(&exists); err != nil {
		return User{}, err
	}
	if exists {
		return User{}, ErrSetupDone
	}
	n.Role = RoleAdmin
	u, err := insertUser(ctx, tx, n)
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

// UpdateUser applies the changes, refusing to leave DocFlow without an active
// administrator. Deactivating a user also ends their sessions.
func (s *Store) UpdateUser(ctx context.Context, id string, up UserUpdate) (User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, lockUserUpdate); err != nil {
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
		var otherActiveAdmins int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM users WHERE role = 'admin' AND active AND id <> $1`, id).Scan(&otherActiveAdmins); err != nil {
			return u, err
		}
		if otherActiveAdmins == 0 {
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

const maxUserAgent = 300

type Session struct {
	ID          string     `json:"-"`
	UserID      string     `json:"-"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	LastSeenAt  time.Time  `json:"last_seen_at"`
	PrevLoginAt *time.Time `json:"prev_login_at,omitempty"`
}

// StartSession stores a new session and moves the user's last login into the
// session's PrevLoginAt, so the dashboard can show "último acesso".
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
	if len(userAgent) > maxUserAgent {
		userAgent = userAgent[:maxUserAgent]
	}
	sess := Session{ID: id, UserID: userID, PrevLoginAt: prev}
	err = tx.QueryRow(ctx, `INSERT INTO sessions (id, user_id, expires_at, prev_login_at, ip, user_agent)
		VALUES ($1, $2, now() + $3::interval, $4, $5, $6) RETURNING created_at, expires_at, last_seen_at`,
		id, userID, ttl.String(), prev, ip, userAgent).Scan(&sess.CreatedAt, &sess.ExpiresAt, &sess.LastSeenAt)
	if err != nil {
		return sess, err
	}
	// Cleaning up expired sessions on each login saves running a separate job.
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE expires_at < now()`); err != nil {
		return sess, err
	}
	return sess, tx.Commit(ctx)
}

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
