package scheduler

import "fmt"

// Violation kinds. A clash is physically impossible (double booking, a break,
// an unavailable teacher, a room that is too small...) and can never be
// allowed. A policy is an institution rule (max periods in a row, lab gap...)
// that a person in charge may knowingly override.
const (
	KindClash  = "clash"
	KindPolicy = "policy"
)

type Violation struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

// Check verifies placements against EVERY hard rule and returns the problems
// found (empty = valid). It is written independently of the solver on purpose:
// the tests use it to catch solver bugs, and the app uses it to vet manual
// edits and anything an AI suggests. It does not require completeness (use
// Missing for that).
func Check(p Problem, pls []Placement) []string {
	vs := CheckDetailed(p, pls)
	if len(vs) == 0 {
		return nil
	}
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = v.Message
	}
	return out
}

// CheckDetailed is Check with each problem classified as a clash or a policy.
func CheckDetailed(p Problem, pls []Placement) []Violation {
	P := len(p.Periods)
	r := p.Rules
	lessons := map[int64]Lesson{}
	for _, l := range p.Lessons {
		lessons[l.ID] = l
	}
	groups := map[int64]Group{}
	for _, g := range p.Groups {
		groups[g.ID] = g
	}
	rooms := map[int64]Room{}
	for _, rm := range p.Rooms {
		rooms[rm.ID] = rm
	}
	teachers := map[int64]Teacher{}
	for _, t := range p.Teachers {
		teachers[t.ID] = t
	}
	unavail := func(slots []Slot) map[Slot]bool {
		m := map[Slot]bool{}
		for _, s := range slots {
			m[s] = true
		}
		return m
	}

	type key struct {
		kind byte
		id   int64
		slot int
	}
	used := map[key]int64{} // who occupies (kind,id,slot): lesson id
	labAt := map[key]int{}  // group -> slot -> index of the lab placement there
	perDay := map[key]int{} // (kind,id,day) -> periods
	teacherWeek := map[int64]int{}
	lessonDay := map[key]int{}  // (lesson, day) -> sessions
	sessions := map[int64]int{} // lesson -> placed sessions
	var errs []Violation
	bad := func(f string, a ...any) { errs = append(errs, Violation{KindClash, fmt.Sprintf(f, a...)}) }
	policy := func(f string, a ...any) { errs = append(errs, Violation{KindPolicy, fmt.Sprintf(f, a...)}) }

	for idx, pl := range pls {
		l, ok := lessons[pl.LessonID]
		if !ok {
			bad("unknown lesson %d", pl.LessonID)
			continue
		}
		if pl.Day < 0 || pl.Day >= p.Days || pl.Start < 0 || pl.Duration <= 0 || pl.Start+pl.Duration > P {
			bad("lesson %d: outside the week grid", pl.LessonID)
			continue
		}
		if pl.TeacherID != l.TeacherID {
			bad("lesson %d: wrong teacher %d", pl.LessonID, pl.TeacherID)
		}
		want := l.Duration
		if want <= 0 {
			want = 1
		}
		if pl.Duration != want {
			bad("lesson %d: duration %d but the lesson needs %d", pl.LessonID, pl.Duration, want)
		}
		sessions[l.ID]++
		room, ok := rooms[pl.RoomID]
		if !ok {
			bad("lesson %d: unknown room %d", pl.LessonID, pl.RoomID)
			continue
		}
		strength := l.RetakeStudents
		everyone := []int64{}
		for _, g := range l.GroupIDs {
			strength += groups[g].Strength
			everyone = append(everyone, g)
		}
		everyone = append(everyone, l.RetakeGroupIDs...)
		switch {
		case l.FixedRoomID != 0 && room.ID != l.FixedRoomID:
			bad("lesson %d: must use room %d", pl.LessonID, l.FixedRoomID)
		case l.FixedRoomID == 0 && room.Kind != l.RoomKind:
			bad("lesson %d: room %q is kind %q, lesson needs %q", pl.LessonID, room.Name, room.Kind, l.RoomKind)
		}
		if room.Capacity > 0 && room.Capacity < strength {
			bad("lesson %d: room %q holds %d but %d students attend", pl.LessonID, room.Name, room.Capacity, strength)
		}

		tUn, rUn := unavail(teachers[pl.TeacherID].Unavailable), unavail(room.Unavailable)
		lessonDay[key{'l', l.ID, pl.Day}]++
		for k := 0; k < pl.Duration; k++ {
			per := pl.Start + k
			slot := pl.Day*P + per
			if p.Periods[per].Break {
				bad("lesson %d: placed on a break (day %d period %d)", pl.LessonID, pl.Day, per)
			}
			if tUn[Slot{pl.Day, per}] {
				bad("lesson %d: teacher %d is unavailable at day %d period %d", pl.LessonID, pl.TeacherID, pl.Day, per)
			}
			if rUn[Slot{pl.Day, per}] {
				bad("lesson %d: room %d is unavailable at day %d period %d", pl.LessonID, pl.RoomID, pl.Day, per)
			}
			mark := func(kind byte, id int64, what string) {
				kk := key{kind, id, slot}
				if other, taken := used[kk]; taken {
					bad("%s %d double-booked at day %d period %d (lessons %d and %d)", what, id, pl.Day, per, other, pl.LessonID)
				} else {
					used[kk] = pl.LessonID
				}
			}
			mark('t', pl.TeacherID, "teacher")
			mark('r', pl.RoomID, "room")
			for _, g := range everyone {
				mark('g', g, "group")
				if unavail(groups[g].Unavailable)[Slot{pl.Day, per}] {
					bad("lesson %d: group %d is unavailable at day %d period %d", pl.LessonID, g, pl.Day, per)
				}
				perDay[key{'g', g, pl.Day}]++
			}
			perDay[key{'t', pl.TeacherID, pl.Day}]++
			teacherWeek[pl.TeacherID]++
			if l.IsLab {
				for _, g := range l.GroupIDs {
					labAt[key{'g', g, slot}] = idx
				}
			}
		}
	}

	// caps
	for kk, n := range perDay {
		switch kk.kind {
		case 'g':
			if r.MaxGroupPerDay > 0 && n > r.MaxGroupPerDay {
				policy("group %d has %d periods on day %d (max %d)", kk.id, n, kk.slot, r.MaxGroupPerDay)
			}
		case 't':
			if m := teachers[kk.id].MaxPerDay; m > 0 && n > m {
				policy("teacher %d has %d periods on day %d (max %d)", kk.id, n, kk.slot, m)
			}
		}
	}
	for id, n := range teacherWeek {
		if m := teachers[id].MaxPerWeek; m > 0 && n > m {
			policy("teacher %d has %d periods this week (max %d)", id, n, m)
		}
	}
	for kk, n := range lessonDay {
		if r.MaxLessonPerDay > 0 && n > r.MaxLessonPerDay {
			policy("lesson %d has %d sessions on day %d (max %d)", kk.id, n, kk.slot, r.MaxLessonPerDay)
		}
	}
	for id, n := range sessions {
		want := lessons[id].Sessions
		if want <= 0 {
			want = 1
		}
		if n > want {
			bad("lesson %d has %d sessions placed but only %d are needed", id, n, want)
		}
	}

	// consecutive limits (a break or a free period ends a run)
	run := func(kind byte, id int64, max int) {
		who := map[byte]string{'g': "group", 't': "teacher"}[kind]
		if max <= 0 {
			return
		}
		for d := 0; d < p.Days; d++ {
			n := 0
			for per := 0; per < P; per++ {
				if _, busy := used[key{kind, id, d*P + per}]; busy {
					n++
					if n > max {
						policy("%s %d has more than %d periods in a row on day %d", who, id, max, d)
						break
					}
				} else {
					n = 0
				}
			}
		}
	}
	for _, g := range p.Groups {
		run('g', g.ID, r.MaxGroupConsecutive)
	}
	for _, t := range p.Teachers {
		run('t', t.ID, r.MaxTeacherConsecutive)
	}

	// lab gap
	if r.LabGap > 0 {
		for idx, pl := range pls {
			l, ok := lessons[pl.LessonID]
			if !ok || !l.IsLab || pl.Day < 0 || pl.Day >= p.Days {
				continue
			}
			base := pl.Day*P + pl.Start
			for _, g := range l.GroupIDs {
				for k := 1; k <= r.LabGap; k++ {
					if pl.Start-k >= 0 {
						if o, hit := labAt[key{'g', g, base - k}]; hit && o != idx {
							policy("group %d: labs of lessons %d and %d are closer than %d free period(s)", g, pl.LessonID, pls[o].LessonID, r.LabGap)
						}
					}
					if pl.Start+pl.Duration-1+k < P {
						if o, hit := labAt[key{'g', g, base + pl.Duration - 1 + k}]; hit && o != idx {
							policy("group %d: labs of lessons %d and %d are closer than %d free period(s)", g, pl.LessonID, pls[o].LessonID, r.LabGap)
						}
					}
				}
			}
		}
	}
	return errs
}

// Missing lists sessions that the placements do not cover (empty = complete).
func Missing(p Problem, pls []Placement) []string {
	got := map[int64]int{}
	for _, pl := range pls {
		got[pl.LessonID]++
	}
	var out []string
	for _, l := range p.Lessons {
		want := l.Sessions
		if want <= 0 {
			want = 1
		}
		if got[l.ID] < want {
			out = append(out, fmt.Sprintf("lesson %s: %d of %d sessions placed", l.Label, got[l.ID], want))
		}
	}
	return out
}
