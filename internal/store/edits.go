package store

import (
	"context"
	"encoding/json"
)

// RawEntries returns a run's entries without names (what the editor works on).
func (s *Store) RawEntries(ctx context.Context, runID int64) ([]Entry, error) {
	rows, err := s.c().query(ctx, `SELECT id, run_id, lesson_id, day, start_period, duration, room_id, teacher_id, source
		FROM timetable_entries WHERE run_id = ? ORDER BY day, start_period, id`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.ID, &e.RunID, &e.LessonID, &e.Day, &e.Start, &e.Duration, &e.RoomID, &e.TeacherID, &e.Source); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// CopyRun makes an editable duplicate of a run (never approved, never shared with the source).
func (s *Store) CopyRun(ctx context.Context, runID int64, params json.RawMessage) (Run, error) {
	var out Run
	err := s.tx(ctx, func(c conn) error {
		src, err := scanRun(c.row(ctx, `SELECT `+runCols+` FROM generation_runs WHERE id = ?`, runID))
		if err != nil {
			return err
		}
		id, err := c.insertID(ctx, `INSERT INTO generation_runs (institution_id, status, seed, placed, total, params, report, error, created_at)
			VALUES (?,?,?,?,?,?,?,?,?)`, src.InstitutionID, src.Status, src.Seed, src.Placed, src.Total, string(params), string(src.Report), "", now())
		if err != nil {
			return err
		}
		if _, err := c.exec(ctx, `INSERT INTO timetable_entries (run_id, lesson_id, day, start_period, duration, room_id, teacher_id, source)
			SELECT ?, lesson_id, day, start_period, duration, room_id, teacher_id, source FROM timetable_entries WHERE run_id = ?`, id, runID); err != nil {
			return err
		}
		out, err = scanRun(c.row(ctx, `SELECT `+runCols+` FROM generation_runs WHERE id = ?`, id))
		return err
	})
	return out, err
}

// EntryChanges is a set of edits applied to one run together or not at all.
type EntryChanges struct {
	Add    []Entry // ids are assigned
	Update []Entry // matched by id (must belong to the run)
	Delete []int64
	// the run's totals after the edit
	Placed, Total int
	Status        string
}

// ApplyEntryChanges writes the edits and the run's new totals in one transaction.
// It returns the new entries with their ids.
func (s *Store) ApplyEntryChanges(ctx context.Context, runID int64, ch EntryChanges) ([]Entry, error) {
	var added []Entry
	err := s.tx(ctx, func(c conn) error {
		for _, id := range ch.Delete {
			res, err := c.exec(ctx, `DELETE FROM timetable_entries WHERE id = ? AND run_id = ?`, id, runID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrNotFound
			}
		}
		for _, e := range ch.Update {
			res, err := c.exec(ctx, `UPDATE timetable_entries SET day=?, start_period=?, duration=?, room_id=?, teacher_id=?, source=? WHERE id = ? AND run_id = ?`,
				e.Day, e.Start, e.Duration, e.RoomID, e.TeacherID, e.Source, e.ID, runID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrNotFound
			}
		}
		for _, e := range ch.Add {
			id, err := c.insertID(ctx, `INSERT INTO timetable_entries (run_id, lesson_id, day, start_period, duration, room_id, teacher_id, source)
				VALUES (?,?,?,?,?,?,?,?)`, runID, e.LessonID, e.Day, e.Start, e.Duration, e.RoomID, e.TeacherID, e.Source)
			if err != nil {
				return err
			}
			e.ID, e.RunID = id, runID
			added = append(added, e)
		}
		_, err := c.exec(ctx, `UPDATE generation_runs SET placed = ?, total = ?, status = ? WHERE id = ?`, ch.Placed, ch.Total, ch.Status, runID)
		return err
	})
	return added, err
}
