package store

import (
	"context"
	"encoding/json"
)

func (s *Store) CreateRun(ctx context.Context, instID, seed int64, params json.RawMessage) (Run, error) {
	if len(params) == 0 {
		params = json.RawMessage("{}")
	}
	r := Run{InstitutionID: instID, Status: "queued", Seed: seed, Params: params, Report: json.RawMessage("{}"), CreatedAt: now()}
	id, err := s.c().insertID(ctx, `INSERT INTO generation_runs (institution_id, status, seed, params, created_at) VALUES (?,?,?,?,?)`,
		instID, r.Status, seed, string(params), r.CreatedAt)
	r.ID = id
	return r, err
}

const runCols = `id, institution_id, status, seed, placed, total, params, report, error, created_at`

func scanRun(r scanner) (Run, error) {
	var x Run
	var params, report string
	if err := r.Scan(&x.ID, &x.InstitutionID, &x.Status, &x.Seed, &x.Placed, &x.Total, &params, &report, &x.Error, &x.CreatedAt); err != nil {
		return x, mapErr(err)
	}
	x.Params, x.Report = json.RawMessage(params), json.RawMessage(report)
	return x, nil
}

func (s *Store) GetRun(ctx context.Context, id int64) (Run, error) {
	return scanRun(s.c().row(ctx, `SELECT `+runCols+` FROM generation_runs WHERE id=?`, id))
}

func (s *Store) ListRuns(ctx context.Context, instID int64) ([]Run, error) {
	rows, err := s.c().query(ctx, `SELECT `+runCols+` FROM generation_runs WHERE institution_id=? ORDER BY id DESC`, instID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RunTotals is the count breakdown used by the /admin dashboard.
type RunTotals struct {
	Total int
	Done  int // status = 'done' or 'partial'
}

// CountRuns totals every generation run across all institutions.
func (s *Store) CountRuns(ctx context.Context) (RunTotals, error) {
	var t RunTotals
	row := s.c().row(ctx, `SELECT COUNT(*), COALESCE(SUM(CASE WHEN status IN ('done','partial') THEN 1 ELSE 0 END), 0) FROM generation_runs`)
	err := row.Scan(&t.Total, &t.Done)
	return t, err
}

func (s *Store) SetRunStatus(ctx context.Context, id int64, status string) error {
	_, err := s.c().exec(ctx, `UPDATE generation_runs SET status=? WHERE id=?`, status, id)
	return err
}

// FinishRun saves the entries and the final status in ONE transaction.
func (s *Store) FinishRun(ctx context.Context, id int64, status string, placed, total int, report json.RawMessage, errMsg string, entries []Entry) error {
	if len(report) == 0 {
		report = json.RawMessage("{}")
	}
	return s.tx(ctx, func(c conn) error {
		for _, e := range entries {
			if e.Source == "" {
				e.Source = "solver"
			}
			if _, err := c.exec(ctx, `INSERT INTO timetable_entries (run_id, lesson_id, day, start_period, duration, room_id, teacher_id, source)
                                VALUES (?,?,?,?,?,?,?,?)`, id, e.LessonID, e.Day, e.Start, e.Duration, e.RoomID, e.TeacherID, e.Source); err != nil {
				return err
			}
		}
		_, err := c.exec(ctx, `UPDATE generation_runs SET status=?, placed=?, total=?, report=?, error=? WHERE id=?`,
			status, placed, total, string(report), errMsg, id)
		return err
	})
}

// ListEntries returns a run's sessions with names. A class filter also returns
// lessons that class attends as a RETAKE.
func (s *Store) ListEntries(ctx context.Context, runID int64, f EntryFilter) ([]EntryView, error) {
	q := `SELECT e.id, e.run_id, e.lesson_id, e.day, e.start_period, e.duration, e.room_id, e.teacher_id, e.source,
                sub.code, sub.name, t.name, r.name, l.is_lab
                FROM timetable_entries e
                JOIN lessons l ON l.id = e.lesson_id
                JOIN subjects sub ON sub.id = l.subject_id
                JOIN teachers t ON t.id = e.teacher_id
                JOIN rooms r ON r.id = e.room_id
                WHERE e.run_id = ?`
	args := []any{runID}
	if f.TeacherID > 0 {
		q += ` AND e.teacher_id = ?`
		args = append(args, f.TeacherID)
	}
	if f.RoomID > 0 {
		q += ` AND e.room_id = ?`
		args = append(args, f.RoomID)
	}
	if f.GroupID > 0 {
		q += ` AND (EXISTS (SELECT 1 FROM lesson_groups x WHERE x.lesson_id = e.lesson_id AND x.group_id = ?)
                        OR EXISTS (SELECT 1 FROM lesson_retake_groups y WHERE y.lesson_id = e.lesson_id AND y.group_id = ?))`
		args = append(args, f.GroupID, f.GroupID)
	}
	q += ` ORDER BY e.day, e.start_period, e.id`
	rows, err := s.c().query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	out := []EntryView{}
	for rows.Next() {
		var v EntryView
		if err := rows.Scan(&v.ID, &v.RunID, &v.LessonID, &v.Day, &v.Start, &v.Duration, &v.RoomID, &v.TeacherID, &v.Source,
			&v.SubjectCode, &v.SubjectName, &v.TeacherName, &v.RoomName, &v.IsLab); err != nil {
			rows.Close()
			return nil, err
		}
		v.GroupNames, v.RetakeNames = []string{}, []string{}
		out = append(out, v)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	// attach class names (done in Go so it is identical on every database)
	names := func(sqlText string, into func(v *EntryView, name string)) error {
		rs, err := s.c().query(ctx, sqlText, runID)
		if err != nil {
			return err
		}
		defer rs.Close()
		byLesson := map[int64][]string{}
		for rs.Next() {
			var lid int64
			var name string
			if err := rs.Scan(&lid, &name); err != nil {
				return err
			}
			byLesson[lid] = append(byLesson[lid], name)
		}
		for i := range out {
			for _, n := range byLesson[out[i].LessonID] {
				into(&out[i], n)
			}
		}
		return rs.Err()
	}
	if err := names(`SELECT lg.lesson_id, g.name FROM lesson_groups lg JOIN student_groups g ON g.id = lg.group_id
                WHERE lg.lesson_id IN (SELECT lesson_id FROM timetable_entries WHERE run_id = ?) ORDER BY g.name`,
		func(v *EntryView, n string) { v.GroupNames = append(v.GroupNames, n) }); err != nil {
		return nil, err
	}
	if err := names(`SELECT rg.lesson_id, g.name FROM lesson_retake_groups rg JOIN student_groups g ON g.id = rg.group_id
                WHERE rg.lesson_id IN (SELECT lesson_id FROM timetable_entries WHERE run_id = ?) ORDER BY g.name`,
		func(v *EntryView, n string) { v.RetakeNames = append(v.RetakeNames, n) }); err != nil {
		return nil, err
	}
	return out, nil
}

// ---- approval ----

func (s *Store) UpsertApproval(ctx context.Context, a Approval) (Approval, error) {
	a.ApprovedAt = now()
	_, err := s.c().exec(ctx, `INSERT INTO approvals (institution_id, run_id, approved_by, effective_from, approved_at) VALUES (?,?,?,?,?)
                ON CONFLICT (institution_id) DO UPDATE SET run_id=excluded.run_id, approved_by=excluded.approved_by,
                effective_from=excluded.effective_from, approved_at=excluded.approved_at`,
		a.InstitutionID, a.RunID, a.ApprovedBy, a.EffectiveFrom, a.ApprovedAt)
	return a, err
}

func (s *Store) GetApproval(ctx context.Context, instID int64) (Approval, error) {
	var a Approval
	err := s.c().row(ctx, `SELECT institution_id, run_id, approved_by, effective_from, approved_at FROM approvals WHERE institution_id=?`, instID).
		Scan(&a.InstitutionID, &a.RunID, &a.ApprovedBy, &a.EffectiveFrom, &a.ApprovedAt)
	return a, mapErr(err)
}

func (s *Store) DeleteApproval(ctx context.Context, instID int64) error {
	_, err := s.c().exec(ctx, `DELETE FROM approvals WHERE institution_id=?`, instID)
	return err
}
