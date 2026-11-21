package store

import (
	"context"
	"errors"
)

// ErrRollback, returned from an InTx callback, rolls the transaction back
// without reporting a failure (used for dry runs).
var ErrRollback = errors.New("rollback requested")

// Tx is a group of operations that succeed or fail together (used by imports).
type Tx struct {
	s *Store
	c conn
}

// InTx runs fn in one transaction. Any error (other than ErrRollback) rolls
// everything back and is returned.
func (s *Store) InTx(ctx context.Context, fn func(tx *Tx) error) error {
	err := s.tx(ctx, func(c conn) error { return fn(&Tx{s: s, c: c}) })
	if errors.Is(err, ErrRollback) {
		return nil
	}
	return err
}

func (t *Tx) UpsertSubject(ctx context.Context, instID int64, code, name string) (Subject, error) {
	if name == "" {
		name = code
	}
	if _, err := t.c.exec(ctx, `INSERT INTO subjects (institution_id, code, name) VALUES (?,?,?)
		ON CONFLICT (institution_id, code) DO UPDATE SET name = excluded.name`, instID, code, name); err != nil {
		return Subject{}, err
	}
	var x Subject
	err := t.c.row(ctx, `SELECT id, code, name FROM subjects WHERE institution_id=? AND code=?`, instID, code).Scan(&x.ID, &x.Code, &x.Name)
	return x, mapErr(err)
}

func (t *Tx) UpsertGroup(ctx context.Context, instID int64, name, level string, strength int) (Group, error) {
	if _, err := t.c.exec(ctx, `INSERT INTO student_groups (institution_id, name, level, strength) VALUES (?,?,?,?)
		ON CONFLICT (institution_id, name) DO UPDATE SET level = excluded.level,
		strength = CASE WHEN excluded.strength > 0 THEN excluded.strength ELSE student_groups.strength END`, instID, name, level, strength); err != nil {
		return Group{}, err
	}
	var g Group
	err := t.c.row(ctx, `SELECT id, name, level, strength FROM student_groups WHERE institution_id=? AND name=?`, instID, name).Scan(&g.ID, &g.Name, &g.Level, &g.Strength)
	return g, mapErr(err)
}

func (t *Tx) UpsertTeacher(ctx context.Context, instID int64, name string) (Teacher, error) {
	if _, err := t.c.exec(ctx, `INSERT INTO teachers (institution_id, name) VALUES (?,?)
		ON CONFLICT (institution_id, name) DO UPDATE SET name = excluded.name`, instID, name); err != nil {
		return Teacher{}, err
	}
	var x Teacher
	err := t.c.row(ctx, `SELECT id, name, max_per_day, max_per_week FROM teachers WHERE institution_id=? AND name=?`, instID, name).Scan(&x.ID, &x.Name, &x.MaxPerDay, &x.MaxPerWeek)
	return x, mapErr(err)
}

func (t *Tx) UpsertRoom(ctx context.Context, instID int64, name, kind string, capacity int) (Room, error) {
	if kind == "" {
		kind = "lecture"
	}
	if _, err := t.c.exec(ctx, `INSERT INTO rooms (institution_id, name, kind, capacity) VALUES (?,?,?,?)
		ON CONFLICT (institution_id, name) DO UPDATE SET kind = excluded.kind`, instID, name, kind, capacity); err != nil {
		return Room{}, err
	}
	var r Room
	err := t.c.row(ctx, `SELECT id, name, kind, capacity FROM rooms WHERE institution_id=? AND name=?`, instID, name).Scan(&r.ID, &r.Name, &r.Kind, &r.Capacity)
	return r, mapErr(err)
}

// FindLesson returns the id of an existing lesson with the same subject,
// teacher, lab-ness and first class (0 if none): used to make imports repeatable.
func (t *Tx) FindLesson(ctx context.Context, instID, subjectID, teacherID, groupID int64, isLab bool) (int64, error) {
	var id int64
	err := t.c.row(ctx, `SELECT l.id FROM lessons l JOIN lesson_groups lg ON lg.lesson_id = l.id
		WHERE l.institution_id=? AND l.subject_id=? AND l.teacher_id=? AND l.is_lab=? AND lg.group_id=? ORDER BY l.id LIMIT 1`,
		instID, subjectID, teacherID, isLab, groupID).Scan(&id)
	if errors.Is(mapErr(err), ErrNotFound) {
		return 0, nil
	}
	return id, mapErr(err)
}

func (t *Tx) CreateLesson(ctx context.Context, instID int64, in LessonInput) (Lesson, error) {
	return t.s.createLesson(ctx, t.c, instID, in)
}

// SetPeriods / SetUnavailable inside a transaction are done through the Store
// outside it; imports only need the creates above.
func (t *Tx) SetUnavailableSlots(ctx context.Context, instID int64, kind string, id int64, slots [][2]int) error {
	for _, sl := range slots {
		if _, err := t.c.exec(ctx, `INSERT INTO unavailable (institution_id, kind, ref_id, day, period) VALUES (?,?,?,?,?)
			ON CONFLICT (kind, ref_id, day, period) DO NOTHING`, instID, kind, id, sl[0], sl[1]); err != nil {
			return err
		}
	}
	return nil
}
