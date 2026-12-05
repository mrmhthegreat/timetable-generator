package service

import (
	"context"
	"fmt"
	"time"

	"github.com/mrmhthegreat/timetable-generator/internal/scheduler"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

// clockMinutes turns "08:45" into minutes after midnight.
func clockMinutes(s string) (int, bool) {
	var h, m int
	if _, err := fmt.Sscanf(s, "%d:%d", &h, &m); err != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

// overlap reports whether [a1,a2) and [b1,b2) share any time.
func overlap(a1, a2, b1, b2 int) bool { return a1 < b2 && b1 < a2 }

// busyElsewhere finds the times at which our teachers are already teaching in
// ANOTHER institution's approved timetable (matched by person_key) and turns
// them into unavailable slots for this institution. Institutions can have
// different bell schedules and working days, so sessions are compared by
// weekday and clock time using each institution's "default" bell schedule.
func (g *Generator) busyElsewhere(ctx context.Context, instID int64, inst store.Institution, periods []store.Period, teachers []store.Teacher) (map[int64][]scheduler.Slot, error) {
	idsByKey := map[string][]int64{}
	var keys []string
	for _, t := range teachers {
		if t.PersonKey == "" {
			continue
		}
		if _, seen := idsByKey[t.PersonKey]; !seen {
			keys = append(keys, t.PersonKey)
		}
		idsByKey[t.PersonKey] = append(idsByKey[t.PersonKey], t.ID)
	}
	if len(keys) == 0 {
		return nil, nil
	}
	sessions, err := g.Store.PersonSessions(ctx, instID, keys)
	if err != nil || len(sessions) == 0 {
		return nil, err
	}

	type bell struct {
		days   []int
		byIdx  map[int]store.TimeRange
		maxIdx int
	}
	cache := map[int64]*bell{}
	load := func(id int64) (*bell, error) {
		if b := cache[id]; b != nil {
			return b, nil
		}
		other, err := g.Store.GetInstitution(ctx, id)
		if err != nil {
			return nil, err
		}
		ps, err := g.Store.ListPeriods(ctx, id)
		if err != nil {
			return nil, err
		}
		b := &bell{days: other.WorkingDays, byIdx: map[int]store.TimeRange{}}
		for _, p := range ps {
			b.byIdx[p.Idx] = p.Times["default"]
			if p.Idx > b.maxIdx {
				b.maxIdx = p.Idx
			}
		}
		cache[id] = b
		return b, nil
	}

	out := map[int64][]scheduler.Slot{}
	for _, s := range sessions {
		b, err := load(s.InstitutionID)
		if err != nil {
			return nil, err
		}
		if s.Day < 0 || s.Day >= len(b.days) {
			continue
		}
		first, ok1 := b.byIdx[s.Start]
		lastIdx := s.Start + s.Duration - 1
		if lastIdx > b.maxIdx {
			lastIdx = b.maxIdx
		}
		last, ok2 := b.byIdx[lastIdx]
		from, okA := clockMinutes(first.Start)
		to, okB := clockMinutes(last.End)
		if !ok1 || !ok2 || !okA || !okB {
			continue
		}
		weekday := b.days[s.Day]
		for d, wd := range inst.WorkingDays {
			if wd != weekday {
				continue
			}
			for _, per := range periods {
				if per.IsBreak {
					continue
				}
				pf, okF := clockMinutes(per.Times["default"].Start)
				pt, okT := clockMinutes(per.Times["default"].End)
				if okF && okT && overlap(from, to, pf, pt) {
					for _, tid := range idsByKey[s.PersonKey] {
						out[tid] = append(out[tid], scheduler.Slot{Day: d, Period: per.Idx})
					}
				}
			}
		}
	}
	return out, nil
}

// ApprovalConflicts lists the places where approving this run would double-book
// a teacher who is linked (by person_key) to a record in another institution
// and is already teaching there at that time.
func (g *Generator) ApprovalConflicts(ctx context.Context, run store.Run) ([]string, error) {
	inst, err := g.Store.GetInstitution(ctx, run.InstitutionID)
	if err != nil {
		return nil, err
	}
	periods, err := g.Store.ListPeriods(ctx, run.InstitutionID)
	if err != nil {
		return nil, err
	}
	teachers, err := g.Store.ListTeachers(ctx, run.InstitutionID)
	if err != nil {
		return nil, err
	}
	busy, err := g.busyElsewhere(ctx, run.InstitutionID, inst, periods, teachers)
	if err != nil || len(busy) == 0 {
		return nil, err
	}
	entries, err := g.Store.RawEntries(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	name := map[int64]string{}
	for _, t := range teachers {
		name[t.ID] = t.Name
	}
	label := map[int]string{}
	for _, p := range periods {
		label[p.Idx] = p.Label
	}
	var out []string
	seen := map[string]bool{}
	for _, e := range entries {
		slots := busy[e.TeacherID]
		for p := e.Start; p < e.Start+e.Duration; p++ {
			for _, s := range slots {
				if s.Day != e.Day || s.Period != p {
					continue
				}
				day := fmt.Sprintf("day %d", e.Day+1)
				if e.Day >= 0 && e.Day < len(inst.WorkingDays) {
					day = time.Weekday(inst.WorkingDays[e.Day] % 7).String()
				}
				pl := label[p]
				if pl == "" {
					pl = fmt.Sprint(p + 1)
				}
				msg := fmt.Sprintf("%s is already teaching in another institution on %s at the time of period %s", name[e.TeacherID], day, pl)
				if !seen[msg] {
					seen[msg] = true
					out = append(out, msg)
				}
			}
		}
	}
	return out, nil
}
