package service

import (
	"context"
	"fmt"
	"sort"
	"time"
)

// SubCandidate is a teacher who could cover an absent teacher's session.
type SubCandidate struct {
	TeacherID      int64  `json:"teacher_id"`
	Name           string `json:"name"`
	SameSubject    bool   `json:"same_subject"`     // already teaches this subject somewhere
	LessonsThatDay int    `json:"lessons_that_day"` // periods already taught on that day
}

// SubSession is one session of the absent teacher with the people who could cover it.
type SubSession struct {
	EntryID     int64          `json:"entry_id"`
	Day         int            `json:"day"`
	DayName     string         `json:"day_name"`
	Start       int            `json:"start"`
	Duration    int            `json:"duration"`
	PeriodLabel string         `json:"period_label"`
	Lesson      string         `json:"lesson"`
	Candidates  []SubCandidate `json:"candidates"`
}

// Substitutes lists, for each session an absent teacher has on one day, who is free to cover it.
// A teacher is free when they teach nothing then in this run, are not marked unavailable
// (including by a linked record in another institution), and would not pass their daily maximum.
// People who already teach the same subject come first, then those with the lightest day.
func (g *Generator) Substitutes(ctx context.Context, runID, teacherID int64, day int) ([]SubSession, error) {
	run, err := g.Store.GetRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	prob, err := g.LoadProblem(ctx, run.InstitutionID)
	if err != nil {
		return nil, err
	}
	inst, err := g.Store.GetInstitution(ctx, run.InstitutionID)
	if err != nil {
		return nil, err
	}
	periods, err := g.Store.ListPeriods(ctx, run.InstitutionID)
	if err != nil {
		return nil, err
	}
	entries, err := g.Store.RawEntries(ctx, runID)
	if err != nil {
		return nil, err
	}
	lessons, err := g.Store.ListLessons(ctx, run.InstitutionID)
	if err != nil {
		return nil, err
	}
	subjectOf := map[int64]int64{}
	teachesSubject := map[int64]map[int64]bool{} // subject -> teachers
	for _, l := range lessons {
		subjectOf[l.ID] = l.SubjectID
		if teachesSubject[l.SubjectID] == nil {
			teachesSubject[l.SubjectID] = map[int64]bool{}
		}
		teachesSubject[l.SubjectID][l.TeacherID] = true
	}
	label := map[int64]string{}
	for _, l := range prob.Lessons {
		label[l.ID] = l.Label
	}
	plabel := map[int]string{}
	for _, p := range periods {
		plabel[p.Idx] = p.Label
	}
	dayName := fmt.Sprintf("day %d", day+1)
	if day >= 0 && day < len(inst.WorkingDays) {
		dayName = time.Weekday(inst.WorkingDays[day] % 7).String()
	}

	// periods each teacher already teaches that day, and how many
	busy := map[int64]map[int]bool{}
	load := map[int64]int{}
	for _, e := range entries {
		if e.Day != day {
			continue
		}
		if busy[e.TeacherID] == nil {
			busy[e.TeacherID] = map[int]bool{}
		}
		for p := e.Start; p < e.Start+e.Duration; p++ {
			busy[e.TeacherID][p] = true
			load[e.TeacherID]++
		}
	}

	var out []SubSession
	for _, e := range entries {
		if e.TeacherID != teacherID || e.Day != day {
			continue
		}
		ss := SubSession{EntryID: e.ID, Day: day, DayName: dayName, Start: e.Start, Duration: e.Duration,
			PeriodLabel: plabel[e.Start], Lesson: label[e.LessonID], Candidates: []SubCandidate{}}
		for _, t := range prob.Teachers {
			if t.ID == teacherID {
				continue
			}
			free := true
			for p := e.Start; p < e.Start+e.Duration && free; p++ {
				if busy[t.ID][p] {
					free = false
				}
				for _, u := range t.Unavailable {
					if u.Day == day && u.Period == p {
						free = false
					}
				}
			}
			if free && t.MaxPerDay > 0 && load[t.ID]+e.Duration > t.MaxPerDay {
				free = false
			}
			if !free {
				continue
			}
			ss.Candidates = append(ss.Candidates, SubCandidate{
				TeacherID: t.ID, Name: t.Name, LessonsThatDay: load[t.ID],
				SameSubject: teachesSubject[subjectOf[e.LessonID]][t.ID],
			})
		}
		sort.SliceStable(ss.Candidates, func(i, j int) bool {
			a, b := ss.Candidates[i], ss.Candidates[j]
			if a.SameSubject != b.SameSubject {
				return a.SameSubject
			}
			if a.LessonsThatDay != b.LessonsThatDay {
				return a.LessonsThatDay < b.LessonsThatDay
			}
			return a.Name < b.Name
		})
		out = append(out, ss)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out, nil
}
