package store

import (
	"context"
	"database/sql"
)

// LessonInput is what a caller sends to create a lesson.
type LessonInput struct {
	SubjectID         int64
	TeacherID         int64
	GroupIDs          []int64
	RoomKind          string
	FixedRoomID       int64
	SessionsPerWeek   int
	PeriodsPerSession int
	IsLab             bool
	Retake            []Retake
}

const maxRetake = 3

func (s *Store) count(ctx context.Context, c conn, table string, instID, id int64) (bool, error) {
	var n int
	err := c.row(ctx, `SELECT COUNT(*) FROM `+table+` WHERE id=? AND institution_id=?`, id, instID).Scan(&n)
	return n > 0, err
}

func (s *Store) CreateLesson(ctx context.Context, instID int64, in LessonInput) (Lesson, error) {
	var out Lesson
	err := s.tx(ctx, func(c conn) error {
		var err error
		out, err = s.createLesson(ctx, c, instID, in)
		return err
	})
	return out, err
}

func (s *Store) createLesson(ctx context.Context, c conn, instID int64, in LessonInput) (out Lesson, err error) {
	if len(in.GroupIDs) == 0 {
		return Lesson{}, invalid("group_ids needs at least one class (several = a merged class)")
	}
	if len(in.Retake) > maxRetake {
		return Lesson{}, invalid("maximum %d retake groups per lesson", maxRetake)
	}
	if in.SessionsPerWeek <= 0 {
		in.SessionsPerWeek = 1
	}
	if in.PeriodsPerSession <= 0 {
		in.PeriodsPerSession = 1
	}
	if in.RoomKind == "" {
		in.RoomKind = "lecture"
		if in.IsLab {
			in.RoomKind = "lab"
		}
	}
	{
		for _, chk := range []struct {
			table string
			id    int64
			what  string
		}{{"subjects", in.SubjectID, "subject"}, {"teachers", in.TeacherID, "teacher"}} {
			ok, err := s.count(ctx, c, chk.table, instID, chk.id)
			if err != nil {
				return out, err
			}
			if !ok {
				return out, invalid("%s %d does not exist in this institution", chk.what, chk.id)
			}
		}
		var fixed any
		if in.FixedRoomID != 0 {
			ok, err := s.count(ctx, c, "rooms", instID, in.FixedRoomID)
			if err != nil {
				return out, err
			}
			if !ok {
				return out, invalid("fixed_room_id %d does not exist in this institution", in.FixedRoomID)
			}
			fixed = in.FixedRoomID
		}
		id, err := c.insertID(ctx, `INSERT INTO lessons (institution_id, subject_id, teacher_id, room_kind, fixed_room_id, sessions_per_week, periods_per_session, is_lab)
			VALUES (?,?,?,?,?,?,?,?)`, instID, in.SubjectID, in.TeacherID, in.RoomKind, fixed, in.SessionsPerWeek, in.PeriodsPerSession, in.IsLab)
		if err != nil {
			return out, err
		}
		main := map[int64]bool{}
		for _, g := range in.GroupIDs {
			ok, err := s.count(ctx, c, "student_groups", instID, g)
			if err != nil {
				return out, err
			}
			if !ok {
				return out, invalid("class %d does not exist in this institution", g)
			}
			if main[g] {
				continue
			}
			main[g] = true
			if _, err := c.exec(ctx, `INSERT INTO lesson_groups (lesson_id, group_id) VALUES (?,?)`, id, g); err != nil {
				return out, err
			}
		}
		for _, r := range in.Retake {
			if err := s.addRetake(ctx, c, instID, id, r); err != nil {
				return out, err
			}
		}
		out = Lesson{ID: id, SubjectID: in.SubjectID, TeacherID: in.TeacherID, RoomKind: in.RoomKind, FixedRoomID: in.FixedRoomID,
			SessionsPerWeek: in.SessionsPerWeek, PeriodsPerSession: in.PeriodsPerSession, IsLab: in.IsLab,
			GroupIDs: in.GroupIDs, Retake: in.Retake, Pins: []Pin{}}
		return out, nil
	}
}

func (s *Store) addRetake(ctx context.Context, c conn, instID, lessonID int64, r Retake) error {
	if r.Students < 0 {
		return invalid("students cannot be negative")
	}
	ok, err := s.count(ctx, c, "student_groups", instID, r.GroupID)
	if err != nil {
		return err
	}
	if !ok {
		return invalid("retake class %d does not exist in this institution", r.GroupID)
	}
	var isMain, others int
	if err := c.row(ctx, `SELECT COUNT(*) FROM lesson_groups WHERE lesson_id=? AND group_id=?`, lessonID, r.GroupID).Scan(&isMain); err != nil {
		return err
	}
	if isMain > 0 {
		return invalid("class %d is already a main class of this lesson", r.GroupID)
	}
	if err := c.row(ctx, `SELECT COUNT(*) FROM lesson_retake_groups WHERE lesson_id=? AND group_id<>?`, lessonID, r.GroupID).Scan(&others); err != nil {
		return err
	}
	if others >= maxRetake {
		return invalid("a lesson can have at most %d retake groups", maxRetake)
	}
	_, err = c.exec(ctx, `INSERT INTO lesson_retake_groups (lesson_id, group_id, students) VALUES (?,?,?)
		ON CONFLICT (lesson_id, group_id) DO UPDATE SET students = excluded.students`, lessonID, r.GroupID, r.Students)
	return err
}

func (s *Store) AddRetake(ctx context.Context, instID, lessonID int64, r Retake) error {
	return s.tx(ctx, func(c conn) error {
		ok, err := s.count(ctx, c, "lessons", instID, lessonID)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		return s.addRetake(ctx, c, instID, lessonID, r)
	})
}

func (s *Store) RemoveRetake(ctx context.Context, instID, lessonID, groupID int64) error {
	return s.affect(ctx, `DELETE FROM lesson_retake_groups WHERE lesson_id=? AND group_id=?
		AND lesson_id IN (SELECT id FROM lessons WHERE institution_id=?)`, lessonID, groupID, instID)
}

// AddPin fixes one session of a lesson at an exact time (roomID 0 = any room).
func (s *Store) AddPin(ctx context.Context, instID, lessonID int64, p Pin) (Pin, error) {
	if p.Day < 0 || p.Start < 0 {
		return p, invalid("day and start must be >= 0")
	}
	err := s.tx(ctx, func(c conn) error {
		ok, err := s.count(ctx, c, "lessons", instID, lessonID)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		var room any
		if p.RoomID != 0 {
			ok, err := s.count(ctx, c, "rooms", instID, p.RoomID)
			if err != nil {
				return err
			}
			if !ok {
				return invalid("room %d does not exist in this institution", p.RoomID)
			}
			room = p.RoomID
		}
		p.ID, err = c.insertID(ctx, `INSERT INTO pins (lesson_id, day, start_period, room_id) VALUES (?,?,?,?)`, lessonID, p.Day, p.Start, room)
		return err
	})
	return p, err
}

func (s *Store) DeletePin(ctx context.Context, instID, pinID int64) error {
	return s.affect(ctx, `DELETE FROM pins WHERE id=? AND lesson_id IN (SELECT id FROM lessons WHERE institution_id=?)`, pinID, instID)
}

func (s *Store) ListLessons(ctx context.Context, instID int64) ([]Lesson, error) {
	rows, err := s.c().query(ctx, `SELECT id, subject_id, teacher_id, room_kind, fixed_room_id, sessions_per_week, periods_per_session, is_lab
		FROM lessons WHERE institution_id=? ORDER BY id`, instID)
	if err != nil {
		return nil, err
	}
	out := []Lesson{}
	idx := map[int64]int{}
	for rows.Next() {
		l := Lesson{GroupIDs: []int64{}, Retake: []Retake{}, Pins: []Pin{}}
		var fixed sql.NullInt64
		if err := rows.Scan(&l.ID, &l.SubjectID, &l.TeacherID, &l.RoomKind, &fixed, &l.SessionsPerWeek, &l.PeriodsPerSession, &l.IsLab); err != nil {
			rows.Close()
			return nil, err
		}
		l.FixedRoomID = fixed.Int64
		idx[l.ID] = len(out)
		out = append(out, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	g, err := s.c().query(ctx, `SELECT lg.lesson_id, lg.group_id FROM lesson_groups lg JOIN lessons l ON l.id=lg.lesson_id
		WHERE l.institution_id=? ORDER BY lg.lesson_id, lg.group_id`, instID)
	if err != nil {
		return nil, err
	}
	for g.Next() {
		var lid, gid int64
		if err := g.Scan(&lid, &gid); err != nil {
			g.Close()
			return nil, err
		}
		out[idx[lid]].GroupIDs = append(out[idx[lid]].GroupIDs, gid)
	}
	g.Close()

	r, err := s.c().query(ctx, `SELECT r.lesson_id, r.group_id, r.students FROM lesson_retake_groups r JOIN lessons l ON l.id=r.lesson_id
		WHERE l.institution_id=? ORDER BY r.lesson_id, r.group_id`, instID)
	if err != nil {
		return nil, err
	}
	for r.Next() {
		var lid int64
		var rt Retake
		if err := r.Scan(&lid, &rt.GroupID, &rt.Students); err != nil {
			r.Close()
			return nil, err
		}
		out[idx[lid]].Retake = append(out[idx[lid]].Retake, rt)
	}
	r.Close()

	p, err := s.c().query(ctx, `SELECT p.id, p.lesson_id, p.day, p.start_period, p.room_id FROM pins p JOIN lessons l ON l.id=p.lesson_id
		WHERE l.institution_id=? ORDER BY p.id`, instID)
	if err != nil {
		return nil, err
	}
	defer p.Close()
	for p.Next() {
		var lid int64
		var pin Pin
		var room sql.NullInt64
		if err := p.Scan(&pin.ID, &lid, &pin.Day, &pin.Start, &room); err != nil {
			return nil, err
		}
		pin.RoomID = room.Int64
		out[idx[lid]].Pins = append(out[idx[lid]].Pins, pin)
	}
	return out, p.Err()
}
