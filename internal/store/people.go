package store

import (
	"context"
	"strings"
)

// PersonSession is one lesson, in another institution's APPROVED timetable,
// taught by a teacher record that shares a person_key with one of ours.
type PersonSession struct {
	PersonKey     string
	InstitutionID int64
	Day           int // index into that institution's working_days
	Start         int // that institution's period idx
	Duration      int
}

// PersonSessions lists the approved sessions of the given people in every
// institution except exceptInst.
func (s *Store) PersonSessions(ctx context.Context, exceptInst int64, keys []string) ([]PersonSession, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(keys)), ",")
	args := []any{exceptInst}
	for _, k := range keys {
		args = append(args, k)
	}
	rows, err := s.c().query(ctx, `
		SELECT t.person_key, a.institution_id, e.day, e.start_period, e.duration
		FROM timetable_entries e
		JOIN teachers t ON t.id = e.teacher_id
		JOIN approvals a ON a.run_id = e.run_id
		WHERE a.institution_id <> ? AND t.person_key IN (`+marks+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PersonSession
	for rows.Next() {
		var p PersonSession
		if err := rows.Scan(&p.PersonKey, &p.InstitutionID, &p.Day, &p.Start, &p.Duration); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
