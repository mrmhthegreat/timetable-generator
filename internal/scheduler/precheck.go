package scheduler

import "fmt"

// Issue is one finding from Precheck.
type Issue struct {
	Severity string `json:"severity"` // "error" = cannot work, "warning" = probably hard
	Message  string `json:"message"`
}

// Precheck is the old "Performing Time Availability Validations" step, done
// properly: it counts demand against supply BEFORE the (slow) search starts,
// so users get a clear reason instead of a failed run.
func Precheck(p Problem) []Issue {
	var out []Issue
	add := func(sev, f string, a ...any) { out = append(out, Issue{sev, fmt.Sprintf(f, a...)}) }

	usable, longest, run := 0, 0, 0
	for _, per := range p.Periods {
		if per.Break {
			run = 0
			continue
		}
		usable++
		run++
		if run > longest {
			longest = run
		}
	}
	if p.Days <= 0 || usable == 0 {
		return []Issue{{"error", "no teachable periods: define days and at least one non-break period"}}
	}
	if len(p.Lessons) == 0 {
		return []Issue{{"error", "there are no lessons to schedule yet: add lessons or import a CSV first"}}
	}
	perWeek := p.Days * usable

	kindDemand := map[string]int{}
	kindRooms := map[string]int{}
	for _, r := range p.Rooms {
		kindRooms[r.Kind]++
	}
	teacherDemand := map[int64]int{}
	groupDemand := map[int64]int{}

	for _, l := range p.Lessons {
		dur, sess := max(l.Duration, 1), max(l.Sessions, 1)
		need := dur * sess
		if dur > longest {
			add("error", "lesson %s needs %d consecutive periods but the longest break-free block is %d", l.Label, dur, longest)
		}
		if l.FixedRoomID == 0 {
			if kindRooms[l.RoomKind] == 0 {
				add("error", "lesson %s needs a room of kind %q but none exists", l.Label, l.RoomKind)
			}
			kindDemand[l.RoomKind] += need
		}
		teacherDemand[l.TeacherID] += need
		for _, g := range append(append([]int64{}, l.GroupIDs...), l.RetakeGroupIDs...) {
			groupDemand[g] += need
		}
	}
	for kind, d := range kindDemand {
		if s := kindRooms[kind] * perWeek; kindRooms[kind] > 0 && d > s {
			add("error", "rooms of kind %q: %d periods needed per week but only %d exist (%d rooms)", kind, d, s, kindRooms[kind])
		}
	}
	for _, t := range p.Teachers {
		d := teacherDemand[t.ID]
		if d == 0 {
			continue
		}
		avail := perWeek - countUnavailable(t.Unavailable, p.Days, p.Periods)
		if t.MaxPerDay > 0 && t.MaxPerDay*p.Days < avail {
			avail = t.MaxPerDay * p.Days
		}
		if t.MaxPerWeek > 0 && t.MaxPerWeek < avail {
			avail = t.MaxPerWeek
		}
		if d > avail {
			add("error", "teacher %s has %d periods to teach but only %d available per week", t.Name, d, avail)
		} else if d*10 > avail*9 {
			add("warning", "teacher %s is above 90%% loaded (%d of %d periods)", t.Name, d, avail)
		}
	}
	for _, g := range p.Groups {
		d := groupDemand[g.ID]
		avail := perWeek - countUnavailable(g.Unavailable, p.Days, p.Periods)
		if m := p.Rules.MaxGroupPerDay; m > 0 && m*p.Days < avail {
			avail = m * p.Days
		}
		if d > avail {
			add("error", "class %s has %d periods per week but only %d can be used", g.Name, d, avail)
		} else if d*10 > avail*9 {
			add("warning", "class %s is above 90%% loaded (%d of %d periods)", g.Name, d, avail)
		}
	}
	return out
}

func countUnavailable(slots []Slot, days int, periods []Period) int {
	seen := map[Slot]bool{}
	n := 0
	for _, s := range slots {
		if s.Day >= 0 && s.Day < days && s.Period >= 0 && s.Period < len(periods) && !periods[s.Period].Break && !seen[s] {
			seen[s] = true
			n++
		}
	}
	return n
}

// HasErrors reports whether any issue is an error.
func HasErrors(issues []Issue) bool {
	for _, i := range issues {
		if i.Severity == "error" {
			return true
		}
	}
	return false
}
