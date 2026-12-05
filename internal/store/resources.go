package store

import (
	"context"
	"strings"
)

func need(name, what string) error {
	if strings.TrimSpace(name) == "" {
		return invalid("%s is required", what)
	}
	return nil
}

func nonNeg(vals ...int) error {
	for _, v := range vals {
		if v < 0 {
			return invalid("numbers cannot be negative")
		}
	}
	return nil
}

// ---- rooms ----

func (s *Store) CreateRoom(ctx context.Context, instID int64, r Room) (Room, error) {
	if err := need(r.Name, "name"); err != nil {
		return r, err
	}
	if err := nonNeg(r.Capacity); err != nil {
		return r, err
	}
	if r.Kind == "" {
		r.Kind = "lecture"
	}
	id, err := s.c().insertID(ctx, `INSERT INTO rooms (institution_id, name, kind, capacity) VALUES (?,?,?,?)`, instID, r.Name, r.Kind, r.Capacity)
	r.ID = id
	return r, err
}

func (s *Store) ListRooms(ctx context.Context, instID int64) ([]Room, error) {
	rows, err := s.c().query(ctx, `SELECT id, name, kind, capacity FROM rooms WHERE institution_id=? ORDER BY name`, instID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Room{}
	for rows.Next() {
		var r Room
		if err := rows.Scan(&r.ID, &r.Name, &r.Kind, &r.Capacity); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) UpdateRoom(ctx context.Context, instID int64, r Room) error {
	if err := need(r.Name, "name"); err != nil {
		return err
	}
	if err := nonNeg(r.Capacity); err != nil {
		return err
	}
	return s.affect(ctx, `UPDATE rooms SET name=?, kind=?, capacity=? WHERE id=? AND institution_id=?`, r.Name, r.Kind, r.Capacity, r.ID, instID)
}

// ---- teachers ----

// NormalizePersonKey makes keys compare reliably ("Ali@School.edu " == "ali@school.edu").
func NormalizePersonKey(k string) string { return strings.ToLower(strings.TrimSpace(k)) }

func (s *Store) CreateTeacher(ctx context.Context, instID int64, t Teacher) (Teacher, error) {
	if err := need(t.Name, "name"); err != nil {
		return t, err
	}
	if err := nonNeg(t.MaxPerDay, t.MaxPerWeek); err != nil {
		return t, err
	}
	t.PersonKey = NormalizePersonKey(t.PersonKey)
	id, err := s.c().insertID(ctx, `INSERT INTO teachers (institution_id, name, max_per_day, max_per_week, person_key) VALUES (?,?,?,?,?)`, instID, t.Name, t.MaxPerDay, t.MaxPerWeek, t.PersonKey)
	t.ID = id
	return t, err
}

func (s *Store) ListTeachers(ctx context.Context, instID int64) ([]Teacher, error) {
	rows, err := s.c().query(ctx, `SELECT id, name, max_per_day, max_per_week, person_key FROM teachers WHERE institution_id=? ORDER BY name`, instID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Teacher{}
	for rows.Next() {
		var t Teacher
		if err := rows.Scan(&t.ID, &t.Name, &t.MaxPerDay, &t.MaxPerWeek, &t.PersonKey); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) UpdateTeacher(ctx context.Context, instID int64, t Teacher) error {
	if err := need(t.Name, "name"); err != nil {
		return err
	}
	if err := nonNeg(t.MaxPerDay, t.MaxPerWeek); err != nil {
		return err
	}
	return s.affect(ctx, `UPDATE teachers SET name=?, max_per_day=?, max_per_week=?, person_key=? WHERE id=? AND institution_id=?`, t.Name, t.MaxPerDay, t.MaxPerWeek, NormalizePersonKey(t.PersonKey), t.ID, instID)
}

// ---- groups (classes / sections / semesters) ----

func (s *Store) CreateGroup(ctx context.Context, instID int64, g Group) (Group, error) {
	if err := need(g.Name, "name"); err != nil {
		return g, err
	}
	if err := nonNeg(g.Strength); err != nil {
		return g, err
	}
	id, err := s.c().insertID(ctx, `INSERT INTO student_groups (institution_id, name, level, strength) VALUES (?,?,?,?)`, instID, g.Name, g.Level, g.Strength)
	g.ID = id
	return g, err
}

func (s *Store) ListGroups(ctx context.Context, instID int64) ([]Group, error) {
	rows, err := s.c().query(ctx, `SELECT id, name, level, strength FROM student_groups WHERE institution_id=? ORDER BY name`, instID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.Name, &g.Level, &g.Strength); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) UpdateGroup(ctx context.Context, instID int64, g Group) error {
	if err := need(g.Name, "name"); err != nil {
		return err
	}
	if err := nonNeg(g.Strength); err != nil {
		return err
	}
	return s.affect(ctx, `UPDATE student_groups SET name=?, level=?, strength=? WHERE id=? AND institution_id=?`, g.Name, g.Level, g.Strength, g.ID, instID)
}

// ---- subjects ----

func (s *Store) CreateSubject(ctx context.Context, instID int64, sub Subject) (Subject, error) {
	if err := need(sub.Code, "code"); err != nil {
		return sub, err
	}
	if sub.Name == "" {
		sub.Name = sub.Code
	}
	id, err := s.c().insertID(ctx, `INSERT INTO subjects (institution_id, code, name) VALUES (?,?,?)`, instID, sub.Code, sub.Name)
	sub.ID = id
	return sub, err
}

func (s *Store) ListSubjects(ctx context.Context, instID int64) ([]Subject, error) {
	rows, err := s.c().query(ctx, `SELECT id, code, name FROM subjects WHERE institution_id=? ORDER BY code`, instID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Subject{}
	for rows.Next() {
		var x Subject
		if err := rows.Scan(&x.ID, &x.Code, &x.Name); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) UpdateSubject(ctx context.Context, instID int64, x Subject) error {
	if err := need(x.Code, "code"); err != nil {
		return err
	}
	return s.affect(ctx, `UPDATE subjects SET code=?, name=? WHERE id=? AND institution_id=?`, x.Code, x.Name, x.ID, instID)
}

// affect runs an UPDATE/DELETE and reports ErrNotFound if nothing matched.
func (s *Store) affect(ctx context.Context, q string, a ...any) error {
	res, err := s.c().exec(ctx, q, a...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Delete removes one record of a kind: room, teacher, group, subject or lesson.
func (s *Store) Delete(ctx context.Context, instID int64, kind string, id int64) error {
	table := map[string]string{"room": "rooms", "teacher": "teachers", "group": "student_groups", "subject": "subjects", "lesson": "lessons"}[kind]
	if table == "" {
		return invalid("unknown kind %q", kind)
	}
	return s.tx(ctx, func(c conn) error {
		res, err := c.exec(ctx, `DELETE FROM `+table+` WHERE id=? AND institution_id=?`, id, instID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		if kind == "room" || kind == "teacher" || kind == "group" {
			_, err = c.exec(ctx, `DELETE FROM unavailable WHERE kind=? AND ref_id=?`, kind, id)
		}
		return err
	})
}

// ---- unavailable times ----

func (s *Store) owns(ctx context.Context, c conn, instID int64, kind string, id int64) error {
	table := map[string]string{"room": "rooms", "teacher": "teachers", "group": "student_groups"}[kind]
	if table == "" {
		return invalid("kind must be teacher, room or group")
	}
	var n int
	if err := c.row(ctx, `SELECT COUNT(*) FROM `+table+` WHERE id=? AND institution_id=?`, id, instID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetUnavailable replaces the unavailable times of one teacher / room / group.
func (s *Store) SetUnavailable(ctx context.Context, instID int64, kind string, id int64, slots [][2]int) error {
	return s.tx(ctx, func(c conn) error {
		if err := s.owns(ctx, c, instID, kind, id); err != nil {
			return err
		}
		if _, err := c.exec(ctx, `DELETE FROM unavailable WHERE kind=? AND ref_id=?`, kind, id); err != nil {
			return err
		}
		for _, sl := range slots {
			if sl[0] < 0 || sl[1] < 0 {
				return invalid("day and period must be >= 0")
			}
			if _, err := c.exec(ctx, `INSERT INTO unavailable (institution_id, kind, ref_id, day, period) VALUES (?,?,?,?,?)
				ON CONFLICT (kind, ref_id, day, period) DO NOTHING`, instID, kind, id, sl[0], sl[1]); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) ListUnavailable(ctx context.Context, instID int64) ([]Unavailable, error) {
	rows, err := s.c().query(ctx, `SELECT kind, ref_id, day, period FROM unavailable WHERE institution_id=? ORDER BY kind, ref_id, day, period`, instID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Unavailable{}
	for rows.Next() {
		var u Unavailable
		if err := rows.Scan(&u.Kind, &u.RefID, &u.Day, &u.Period); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
