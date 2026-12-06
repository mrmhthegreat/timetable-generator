package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// Roles, from least to most powerful.
const (
	RoleViewer = "viewer" // look at everything
	RoleEditor = "editor" // change data, import, generate, hand-edit timetables
	RoleOwner  = "owner"  // + approve, settings, manage this institution's users
	RoleAdmin  = "admin"  // the whole installation (no institution)
)

func validRole(r string) bool {
	return r == RoleViewer || r == RoleEditor || r == RoleOwner || r == RoleAdmin
}

type User struct {
	ID            int64  `json:"id"`
	InstitutionID int64  `json:"institution_id"` // 0 = administrator of everything
	Username      string `json:"username"`
	DisplayName   string `json:"display_name"`
	Role          string `json:"role"`
	Active        bool   `json:"active"`
	CreatedAt     string `json:"created_at"`
	LastLogin     string `json:"last_login"`
}

func normUsername(u string) string { return strings.ToLower(strings.TrimSpace(u)) }

func (s *Store) CreateUser(ctx context.Context, u User, passwordHash string) (User, error) {
	u.Username = normUsername(u.Username)
	if len(u.Username) < 3 || strings.ContainsAny(u.Username, " \t\n") {
		return u, invalid("username must be at least 3 characters, without spaces")
	}
	if !validRole(u.Role) {
		return u, invalid("role must be viewer, editor, owner or admin")
	}
	if (u.Role == RoleAdmin) != (u.InstitutionID == 0) {
		return u, invalid("an admin belongs to no institution; every other role needs one")
	}
	var inst any
	if u.InstitutionID != 0 {
		inst = u.InstitutionID
	}
	u.Active, u.CreatedAt = true, now()
	id, err := s.c().insertID(ctx, `INSERT INTO users (institution_id, username, display_name, password_hash, role, active, created_at)
                VALUES (?,?,?,?,?,?,?)`, inst, u.Username, u.DisplayName, passwordHash, u.Role, true, u.CreatedAt)
	u.ID = id
	return u, err
}

const userCols = `id, institution_id, username, display_name, role, active, created_at, last_login`

func scanUser(r scanner) (User, error) {
	var u User
	var inst sql.NullInt64
	err := r.Scan(&u.ID, &inst, &u.Username, &u.DisplayName, &u.Role, &u.Active, &u.CreatedAt, &u.LastLogin)
	u.InstitutionID = inst.Int64
	return u, mapErr(err)
}

// UserByUsername also returns the stored password hash (for login only).
func (s *Store) UserByUsername(ctx context.Context, username string) (User, string, error) {
	var hash string
	row := s.c().row(ctx, `SELECT `+userCols+`, password_hash FROM users WHERE username = ?`, normUsername(username))
	var u User
	var inst sql.NullInt64
	err := row.Scan(&u.ID, &inst, &u.Username, &u.DisplayName, &u.Role, &u.Active, &u.CreatedAt, &u.LastLogin, &hash)
	u.InstitutionID = inst.Int64
	return u, hash, mapErr(err)
}

func (s *Store) GetUser(ctx context.Context, id int64) (User, error) {
	return scanUser(s.c().row(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

// ListUsers: instID 0 lists everyone, otherwise one institution's users.
func (s *Store) ListUsers(ctx context.Context, instID int64) ([]User, error) {
	q, args := `SELECT `+userCols+` FROM users ORDER BY username`, []any{}
	if instID != 0 {
		q, args = `SELECT `+userCols+` FROM users WHERE institution_id = ? ORDER BY username`, []any{instID}
	}
	rows, err := s.c().query(ctx, q, args...)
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

func (s *Store) HasUsers(ctx context.Context) (bool, error) {
	var n int
	err := s.c().row(ctx, `SELECT COUNT(*) FROM (SELECT 1 FROM users LIMIT 1) t`).Scan(&n)
	return n > 0, err
}

func (s *Store) HasAdmin(ctx context.Context) (bool, error) {
	var n int
	err := s.c().row(ctx, `SELECT COUNT(*) FROM users WHERE role = ?`, RoleAdmin).Scan(&n)
	return n > 0, err
}

// UserChange: nil fields are left alone.
type UserChange struct {
	DisplayName  *string
	Role         *string
	Active       *bool
	PasswordHash *string
}

// UpdateUser changes a user. instID restricts it to one institution's users (0 = any).
// A deactivated user or a changed password is logged out everywhere.
func (s *Store) UpdateUser(ctx context.Context, instID, id int64, ch UserChange) error {
	return s.tx(ctx, func(c conn) error {
		var u User
		var inst sql.NullInt64
		err := c.row(ctx, `SELECT id, institution_id, role FROM users WHERE id = ?`, id).Scan(&u.ID, &inst, &u.Role)
		if err != nil {
			return mapErr(err)
		}
		if instID != 0 && inst.Int64 != instID {
			return ErrNotFound
		}
		if ch.Role != nil {
			if !validRole(*ch.Role) || (*ch.Role == RoleAdmin) != (inst.Int64 == 0) {
				return invalid("that role does not fit this user (admins belong to no institution)")
			}
			if _, err := c.exec(ctx, `UPDATE users SET role = ? WHERE id = ?`, *ch.Role, id); err != nil {
				return err
			}
		}
		if ch.DisplayName != nil {
			if _, err := c.exec(ctx, `UPDATE users SET display_name = ? WHERE id = ?`, *ch.DisplayName, id); err != nil {
				return err
			}
		}
		if ch.Active != nil {
			if _, err := c.exec(ctx, `UPDATE users SET active = ? WHERE id = ?`, *ch.Active, id); err != nil {
				return err
			}
		}
		if ch.PasswordHash != nil {
			if _, err := c.exec(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, *ch.PasswordHash, id); err != nil {
				return err
			}
		}
		if (ch.Active != nil && !*ch.Active) || ch.PasswordHash != nil {
			if _, err := c.exec(ctx, `DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) DeleteUser(ctx context.Context, instID, id int64) error {
	if instID == 0 {
		return s.affect(ctx, `DELETE FROM users WHERE id = ?`, id)
	}
	return s.affect(ctx, `DELETE FROM users WHERE id = ? AND institution_id = ?`, id, instID)
}

func (s *Store) TouchLogin(ctx context.Context, id int64) {
	_, _ = s.c().exec(ctx, `UPDATE users SET last_login = ? WHERE id = ?`, now(), id)
}

// ---- sessions ----

func (s *Store) CreateSession(ctx context.Context, userID int64, tokenHash string, ttl time.Duration) (time.Time, error) {
	exp := time.Now().UTC().Add(ttl)
	_, err := s.c().exec(ctx, `INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES (?,?,?,?)`,
		tokenHash, userID, now(), exp.Format(time.RFC3339))
	// housekeeping: forget sessions that ran out
	_, _ = s.c().exec(ctx, `DELETE FROM sessions WHERE expires_at < ?`, now())
	return exp, err
}

// UserBySession returns the user for a valid, unexpired session of an active user.
func (s *Store) UserBySession(ctx context.Context, tokenHash string) (User, error) {
	u, err := scanUser(s.c().row(ctx, `SELECT u.id, u.institution_id, u.username, u.display_name, u.role, u.active, u.created_at, u.last_login
                FROM sessions s JOIN users u ON u.id = s.user_id
                WHERE s.token_hash = ? AND s.expires_at > ? AND u.active = ?`, tokenHash, now(), true))
	return u, err
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := s.c().exec(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

// DeleteUserSessions logs a user out everywhere, optionally keeping one session.
func (s *Store) DeleteUserSessions(ctx context.Context, userID int64, keepHash string) error {
	_, err := s.c().exec(ctx, `DELETE FROM sessions WHERE user_id = ? AND token_hash <> ?`, userID, keepHash)
	return err
}

// ---- audit trail ----

type AuditRow struct {
	ID            int64  `json:"id"`
	InstitutionID int64  `json:"institution_id"`
	UserID        int64  `json:"user_id"`
	Actor         string `json:"actor"`
	Action        string `json:"action"`
	Detail        string `json:"detail"`
	At            string `json:"at"`
}

// Audit records who did what. Failures to write are returned but callers
// normally just log them: an audit hiccup must not block the real work.
func (s *Store) Audit(ctx context.Context, instID, userID int64, actor, action, detail string) error {
	if len(detail) > 2000 {
		detail = detail[:2000]
	}
	_, err := s.c().exec(ctx, `INSERT INTO audit_log (institution_id, user_id, actor, action, detail, at) VALUES (?,?,?,?,?,?)`,
		instID, userID, actor, action, detail, now())
	return err
}

func (s *Store) ListAudit(ctx context.Context, instID int64, limit int) ([]AuditRow, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	rows, err := s.c().query(ctx, `SELECT id, institution_id, user_id, actor, action, detail, at FROM audit_log
                WHERE institution_id = ? ORDER BY id DESC LIMIT ?`, instID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditRow{}
	for rows.Next() {
		var a AuditRow
		if err := rows.Scan(&a.ID, &a.InstitutionID, &a.UserID, &a.Actor, &a.Action, &a.Detail, &a.At); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListAllAudit returns the most recent audit events across every institution.
// It is used by the /admin dashboard; per-institution views still use ListAudit.
func (s *Store) ListAllAudit(ctx context.Context, limit int) ([]AuditRow, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	rows, err := s.c().query(ctx, `SELECT id, institution_id, user_id, actor, action, detail, at FROM audit_log
                ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditRow{}
	for rows.Next() {
		var a AuditRow
		if err := rows.Scan(&a.ID, &a.InstitutionID, &a.UserID, &a.Actor, &a.Action, &a.Detail, &a.At); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
