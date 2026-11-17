package scheduler

import "sort"

// ---- helpers for editing a finished timetable by hand ----------------------

// Diff returns the violations in `after` that were not already in `before`.
// Editing is judged by what the edit itself breaks, so an old problem that
// was already there never blocks an unrelated change.
func Diff(p Problem, before, after []Placement) []Violation {
	return newViolations(CheckDetailed(p, before), CheckDetailed(p, after))
}

func newViolations(base, after []Violation) []Violation {
	seen := map[string]int{}
	for _, v := range base {
		seen[v.Message]++
	}
	var out []Violation
	for _, v := range after {
		if seen[v.Message] > 0 {
			seen[v.Message]--
			continue
		}
		out = append(out, v)
	}
	return out
}

type lookup struct {
	p       Problem
	lessons map[int64]Lesson
	groups  map[int64]Group
	rooms   map[int64]Room
}

func newLookup(p Problem) *lookup {
	l := &lookup{p: p, lessons: map[int64]Lesson{}, groups: map[int64]Group{}, rooms: map[int64]Room{}}
	for _, x := range p.Lessons {
		l.lessons[x.ID] = x
	}
	for _, x := range p.Groups {
		l.groups[x.ID] = x
	}
	for _, x := range p.Rooms {
		l.rooms[x.ID] = x
	}
	return l
}

// roomAllowed: is this room the right kind, big enough, or the lesson's fixed room?
func (l *lookup) roomAllowed(lesson Lesson, rm Room) bool {
	if lesson.FixedRoomID != 0 {
		if rm.ID != lesson.FixedRoomID {
			return false
		}
	} else if rm.Kind != lesson.RoomKind {
		return false
	}
	strength := lesson.RetakeStudents
	for _, g := range lesson.GroupIDs {
		strength += l.groups[g].Strength
	}
	return rm.Capacity <= 0 || rm.Capacity >= strength
}

// roomFree: nobody else uses the room at that time and it is not closed then.
func (l *lookup) roomFree(pls []Placement, skip int, day, start, dur int, rm Room) bool {
	for _, u := range rm.Unavailable {
		if u.Day == day && u.Period >= start && u.Period < start+dur {
			return false
		}
	}
	for j, o := range pls {
		if j == skip || o.RoomID != rm.ID || o.Day != day {
			continue
		}
		if o.Start < start+dur && start < o.Start+o.Duration {
			return false
		}
	}
	return true
}

// findRoom prefers the placement's current room, then any allowed free room.
func (l *lookup) findRoom(pls []Placement, idx, day, start int) (int64, bool) {
	pl := pls[idx]
	lesson, ok := l.lessons[pl.LessonID]
	if !ok {
		return 0, false
	}
	if cur, ok := l.rooms[pl.RoomID]; ok && l.roomAllowed(lesson, cur) && l.roomFree(pls, idx, day, start, pl.Duration, cur) {
		return cur.ID, true
	}
	for _, rm := range l.p.Rooms {
		if l.roomAllowed(lesson, rm) && l.roomFree(pls, idx, day, start, pl.Duration, rm) {
			return rm.ID, true
		}
	}
	return 0, false
}

// FindRoom picks a room for pls[idx] if it moved to (day,start): its current
// room if that still works, otherwise any suitable free room.
func FindRoom(p Problem, pls []Placement, idx, day, start int) (int64, bool) {
	return newLookup(p).findRoom(pls, idx, day, start)
}

// Option is one place a session could be moved to.
type Option struct {
	Day        int      `json:"day"`
	Start      int      `json:"start"`
	RoomID     int64    `json:"room_id"`
	RuleBreaks []string `json:"rule_breaks"` // empty = perfectly fine; otherwise a policy rule would be bent
}

// options evaluates every day/period for pls[idx] against a baseline of
// pre-existing violations. skipSame leaves out the session's current place.
func (l *lookup) options(pls []Placement, idx int, base []Violation, skipSame bool) []Option {
	p := l.p
	cur := pls[idx]
	var out []Option
	for day := 0; day < p.Days; day++ {
		for start := 0; start+cur.Duration <= len(p.Periods); start++ {
			room, ok := l.findRoom(pls, idx, day, start)
			if !ok || (skipSame && day == cur.Day && start == cur.Start && room == cur.RoomID) {
				continue
			}
			trial := append([]Placement(nil), pls...)
			trial[idx] = Placement{LessonID: cur.LessonID, Day: day, Start: start, Duration: cur.Duration, RoomID: room, TeacherID: cur.TeacherID}
			clash, rules := false, []string{}
			for _, v := range newViolations(base, CheckDetailed(p, trial)) {
				if v.Kind == KindClash {
					clash = true
					break
				}
				rules = append(rules, v.Message)
			}
			if !clash {
				out = append(out, Option{Day: day, Start: start, RoomID: room, RuleBreaks: rules})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i].RuleBreaks) < len(out[j].RuleBreaks) })
	return out
}

// Alternatives lists every day/period where pls[idx] could go without any
// physical clash. Options that would bend an institution rule are included
// but carry the rule in RuleBreaks. Best (no rule broken) first.
func Alternatives(p Problem, pls []Placement, idx int) []Option {
	if idx < 0 || idx >= len(pls) {
		return nil
	}
	return newLookup(p).options(pls, idx, CheckDetailed(p, pls), true)
}

// AddOptions lists where one more session of a lesson could be put (used to
// place a session the generator could not fit).
func AddOptions(p Problem, pls []Placement, lessonID int64) []Option {
	l := newLookup(p)
	lesson, ok := l.lessons[lessonID]
	if !ok {
		return nil
	}
	dur := lesson.Duration
	if dur <= 0 {
		dur = 1
	}
	base := CheckDetailed(p, pls)
	with := append(append([]Placement(nil), pls...), Placement{LessonID: lessonID, Duration: dur, TeacherID: lesson.TeacherID})
	return l.options(with, len(with)-1, base, false)
}
