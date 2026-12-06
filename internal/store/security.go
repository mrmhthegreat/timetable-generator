package store

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// NormalizeEmail makes addresses compare reliably.
func NormalizeEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

// UserSecurity is the sign-in security data of one person, kept apart from User
// so it is never sent out by accident in a JSON response.
type UserSecurity struct {
	Email       string
	TOTPSecret  string
	TOTPEnabled bool
	TOTPLast    int64 // the last 30-second step accepted, so a code cannot be used twice
}

func (s *Store) UserSecurity(ctx context.Context, id int64) (UserSecurity, error) {
	var u UserSecurity
	err := s.c().row(ctx, `SELECT email, totp_secret, totp_enabled, totp_last FROM users WHERE id = ?`, id).
		Scan(&u.Email, &u.TOTPSecret, &u.TOTPEnabled, &u.TOTPLast)
	return u, mapErr(err)
}

// SetTOTP stores (or clears) a person's two-factor secret.
func (s *Store) SetTOTP(ctx context.Context, id int64, secret string, enabled bool) error {
	return s.affect(ctx, `UPDATE users SET totp_secret = ?, totp_enabled = ?, totp_last = 0 WHERE id = ?`, secret, enabled, id)
}

// AcceptTOTPStep records a used step. It returns false if that step (or a later one) was already used.
func (s *Store) AcceptTOTPStep(ctx context.Context, id, step int64) (bool, error) {
	res, err := s.c().exec(ctx, `UPDATE users SET totp_last = ? WHERE id = ? AND totp_last < ?`, step, id, step)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) SetEmail(ctx context.Context, id int64, email string) error {
	return s.affect(ctx, `UPDATE users SET email = ? WHERE id = ?`, NormalizeEmail(email), id)
}

// UserIDByEmail finds the person with this address (the first, if an address is shared).
func (s *Store) UserIDByEmail(ctx context.Context, email string) (int64, error) {
	email = NormalizeEmail(email)
	if email == "" {
		return 0, ErrNotFound
	}
	var id int64
	err := s.c().row(ctx, `SELECT id FROM users WHERE email = ? AND active = ? ORDER BY id LIMIT 1`, email, true).Scan(&id)
	return id, mapErr(err)
}

// ---- password reset links ----

func (s *Store) CreateReset(ctx context.Context, userID int64, tokenHash string, ttl time.Duration) error {
	exp := time.Now().UTC().Add(ttl).Format(time.RFC3339)
	if _, err := s.c().exec(ctx, `INSERT INTO password_resets (token_hash, user_id, expires_at, created_at) VALUES (?,?,?,?)`, tokenHash, userID, exp, now()); err != nil {
		return err
	}
	_, _ = s.c().exec(ctx, `DELETE FROM password_resets WHERE expires_at < ?`, now())
	return nil
}

// ResetValid says whether a reset link is still usable, without using it up.
func (s *Store) ResetValid(ctx context.Context, tokenHash string) bool {
	var exp string
	if err := s.c().row(ctx, `SELECT expires_at FROM password_resets WHERE token_hash = ?`, tokenHash).Scan(&exp); err != nil {
		return false
	}
	return exp > now()
}

// ConsumeReset uses a reset link up and returns whose it was. A link works once.
func (s *Store) ConsumeReset(ctx context.Context, tokenHash string) (int64, error) {
	var uid int64
	var exp string
	err := s.c().row(ctx, `SELECT user_id, expires_at FROM password_resets WHERE token_hash = ?`, tokenHash).Scan(&uid, &exp)
	if err != nil {
		return 0, mapErr(err)
	}
	res, err := s.c().exec(ctx, `DELETE FROM password_resets WHERE token_hash = ?`, tokenHash)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 || exp <= now() {
		return 0, ErrNotFound
	}
	return uid, nil
}

// ---- freezing ----

func (s *Store) SetInstitutionLocked(ctx context.Context, id int64, locked bool) error {
	return s.affect(ctx, `UPDATE institutions SET locked = ? WHERE id = ?`, locked, id)
}

// ---- undo history for hand edits ----

const maxSnapshots = 30

// SaveSnapshot remembers a run's sessions as they were before an edit.
func (s *Store) SaveSnapshot(ctx context.Context, runID int64, actor string, placed, total int, status string, entries []Entry) error {
	raw, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	if _, err := s.c().insertID(ctx, `INSERT INTO run_snapshots (run_id, actor, created_at, placed, total, status, entries) VALUES (?,?,?,?,?,?,?)`,
		runID, actor, now(), placed, total, status, string(raw)); err != nil {
		return err
	}
	// keep the newest few only
	_, _ = s.c().exec(ctx, `DELETE FROM run_snapshots WHERE run_id = ? AND id NOT IN (SELECT id FROM (SELECT id FROM run_snapshots WHERE run_id = ? ORDER BY id DESC LIMIT `+itoa(maxSnapshots)+`) t)`, runID, runID)
	return nil
}

// CountSnapshots tells how many edits can still be undone.
func (s *Store) CountSnapshots(ctx context.Context, runID int64) int {
	var n int
	_ = s.c().row(ctx, `SELECT COUNT(*) FROM run_snapshots WHERE run_id = ?`, runID).Scan(&n)
	return n
}

// UndoLast puts a run back as it was before its most recent edit (ErrNotFound if there is nothing to undo).
func (s *Store) UndoLast(ctx context.Context, runID int64) error {
	return s.tx(ctx, func(c conn) error {
		var id int64
		var raw, status string
		var placed, total int
		if err := c.row(ctx, `SELECT id, entries, placed, total, status FROM run_snapshots WHERE run_id = ? ORDER BY id DESC LIMIT 1`, runID).
			Scan(&id, &raw, &placed, &total, &status); err != nil {
			return mapErr(err)
		}
		var entries []Entry
		if err := json.Unmarshal([]byte(raw), &entries); err != nil {
			return err
		}
		if _, err := c.exec(ctx, `DELETE FROM timetable_entries WHERE run_id = ?`, runID); err != nil {
			return err
		}
		for _, e := range entries {
			if _, err := c.insertID(ctx, `INSERT INTO timetable_entries (run_id, lesson_id, day, start_period, duration, room_id, teacher_id, source)
				VALUES (?,?,?,?,?,?,?,?)`, runID, e.LessonID, e.Day, e.Start, e.Duration, e.RoomID, e.TeacherID, e.Source); err != nil {
				return err
			}
		}
		if _, err := c.exec(ctx, `UPDATE generation_runs SET placed = ?, total = ?, status = ? WHERE id = ?`, placed, total, status, runID); err != nil {
			return err
		}
		_, err := c.exec(ctx, `DELETE FROM run_snapshots WHERE id = ?`, id)
		return err
	})
}

// ---- people: teacher records linked across institutions ----

type PersonLink struct {
	PersonKey     string `json:"person_key"`
	InstitutionID int64  `json:"institution_id"`
	Institution   string `json:"institution"`
	TeacherID     int64  `json:"teacher_id"`
	TeacherName   string `json:"teacher_name"`
}

// ListPeople lists every teacher record that has a person_key, grouped by key.
func (s *Store) ListPeople(ctx context.Context) ([]PersonLink, error) {
	rows, err := s.c().query(ctx, `SELECT t.person_key, i.id, i.name, t.id, t.name
		FROM teachers t JOIN institutions i ON i.id = t.institution_id
		WHERE t.person_key <> '' ORDER BY t.person_key, i.name, t.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PersonLink{}
	for rows.Next() {
		var p PersonLink
		if err := rows.Scan(&p.PersonKey, &p.InstitutionID, &p.Institution, &p.TeacherID, &p.TeacherName); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
