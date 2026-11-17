package scheduler

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"runtime"
	"sort"
	"sync"
	"time"
)

func (o Options) withDefaults(events int) Options {
	if o.Timeout <= 0 {
		o.Timeout = 20 * time.Second
	}
	if o.Workers <= 0 {
		o.Workers = runtime.NumCPU()
	}
	if o.Seed == 0 {
		o.Seed = time.Now().UnixNano()
	}
	if o.NodeBudget <= 0 {
		o.NodeBudget = 3000
	}
	if o.MaxBranch <= 0 {
		o.MaxBranch = 8
	}
	if o.RepairIter <= 0 {
		o.RepairIter = 3000 + 40*events
	}
	return o
}

// ---- prepared problem (read-only, shared by all workers) -------------------

const (
	slotFree    int32 = -1 // nobody is using this cell
	slotBlocked int32 = -2 // unavailable (teacher off, room closed, ...)
)

// event = ONE session of a lesson that needs a place in the week.
type event struct {
	lesson, session, teacher, dur int
	groups                        []int // main groups first (nMain of them), then retake groups
	nMain                         int
	lab                           bool
	rooms                         []int // compatible room indexes
	base                          float64
	pin                           *pinSpec // non-nil = fixed by a human, never moved
}

type pinSpec struct{ day, start, room int } // room -1 = any

type prepared struct {
	D, P                int
	breakP              []bool
	teacherIDs          []int64
	teacherMax          []int
	teacherWeek         []int
	roomIDs             []int64
	lessonIDs           []int64
	lessonLabels        []string
	events              []event
	search              []int // events the solver may place (everything not pinned)
	unplaced            []Unplaced
	baseT, baseG, baseR [][]int32 // free / blocked cells before anything is placed
	nGroups             int
	rules               Rules
	preferred           map[int]map[int]float64 // lesson idx -> slot idx -> bonus
}

func prepare(p Problem, h Hints) (*prepared, error) {
	if p.Days <= 0 || len(p.Periods) == 0 {
		return nil, errors.New("scheduler: need at least one day and one period")
	}
	pr := &prepared{D: p.Days, P: len(p.Periods), nGroups: len(p.Groups), rules: p.Rules.withDefaults()}
	pr.breakP = make([]bool, pr.P)
	usable := 0
	for i, per := range p.Periods {
		pr.breakP[i] = per.Break
		if !per.Break {
			usable++
		}
	}
	if usable == 0 {
		return nil, errors.New("scheduler: every period is a break")
	}

	row := func(slots []Slot) []int32 {
		r := make([]int32, pr.D*pr.P)
		for i := range r {
			r[i] = slotFree
		}
		for _, s := range slots {
			if s.Day >= 0 && s.Day < pr.D && s.Period >= 0 && s.Period < pr.P {
				r[s.Day*pr.P+s.Period] = slotBlocked
			}
		}
		return r
	}
	teacherIdx := map[int64]int{}
	for i, t := range p.Teachers {
		teacherIdx[t.ID] = i
		pr.teacherIDs = append(pr.teacherIDs, t.ID)
		max := t.MaxPerDay
		if max <= 0 {
			max = pr.P
		}
		pr.teacherMax = append(pr.teacherMax, max)
		pr.teacherWeek = append(pr.teacherWeek, t.MaxPerWeek)
		pr.baseT = append(pr.baseT, row(t.Unavailable))
	}
	groupIdx := map[int64]int{}
	for i, g := range p.Groups {
		groupIdx[g.ID] = i
		pr.baseG = append(pr.baseG, row(g.Unavailable))
	}
	roomIdx := map[int64]int{}
	for i, r := range p.Rooms {
		roomIdx[r.ID] = i
		pr.roomIDs = append(pr.roomIDs, r.ID)
		pr.baseR = append(pr.baseR, row(r.Unavailable))
	}

	teacherLoad := make([]int, len(p.Teachers))
	lessonIdx := map[int64]int{}
	for li, l := range p.Lessons {
		lessonIdx[l.ID] = li
		pr.lessonIDs = append(pr.lessonIDs, l.ID)
		pr.lessonLabels = append(pr.lessonLabels, l.Label)
		ti, ok := teacherIdx[l.TeacherID]
		if !ok {
			return nil, fmt.Errorf("lesson %d: unknown teacher %d", l.ID, l.TeacherID)
		}
		if len(l.GroupIDs) == 0 {
			return nil, fmt.Errorf("lesson %d has no student groups", l.ID)
		}
		var gs []int
		strength := 0
		seen := map[int]bool{}
		for _, gid := range l.GroupIDs {
			gi, ok := groupIdx[gid]
			if !ok {
				return nil, fmt.Errorf("lesson %d: unknown group %d", l.ID, gid)
			}
			if seen[gi] {
				continue
			}
			seen[gi] = true
			gs = append(gs, gi)
			strength += p.Groups[gi].Strength
		}
		nMain := len(gs)
		for _, gid := range l.RetakeGroupIDs {
			gi, ok := groupIdx[gid]
			if !ok {
				return nil, fmt.Errorf("lesson %d: unknown retake group %d", l.ID, gid)
			}
			if seen[gi] {
				return nil, fmt.Errorf("lesson %d: group %d is both a main and a retake group", l.ID, gid)
			}
			seen[gi] = true
			gs = append(gs, gi)
		}
		strength += l.RetakeStudents
		dur, sessions := l.Duration, l.Sessions
		if dur <= 0 {
			dur = 1
		}
		if sessions <= 0 {
			sessions = 1
		}
		if len(l.Pins) > sessions {
			return nil, fmt.Errorf("lesson %s: %d pins but only %d sessions", l.Label, len(l.Pins), sessions)
		}

		var rooms []int
		if l.FixedRoomID != 0 {
			ri, ok := roomIdx[l.FixedRoomID]
			if !ok {
				return nil, fmt.Errorf("lesson %s: unknown fixed room %d", l.Label, l.FixedRoomID)
			}
			if c := p.Rooms[ri].Capacity; c <= 0 || c >= strength {
				rooms = []int{ri}
			}
		} else {
			for ri, r := range p.Rooms {
				if r.Kind == l.RoomKind && (r.Capacity <= 0 || r.Capacity >= strength) {
					rooms = append(rooms, ri)
				}
			}
		}
		teacherLoad[ti] += dur * sessions
		for s := 0; s < sessions; s++ {
			if len(rooms) == 0 {
				pr.unplaced = append(pr.unplaced, Unplaced{
					LessonID: l.ID, Label: l.Label, Session: s + 1,
					Reason: fmt.Sprintf("no room of kind %q fits %d students", l.RoomKind, strength),
				})
				continue
			}
			ev := event{lesson: li, session: s + 1, teacher: ti, dur: dur, groups: gs, nMain: nMain, lab: l.IsLab, rooms: rooms}
			if s < len(l.Pins) {
				pin := l.Pins[s]
				ps := &pinSpec{day: pin.Day, start: pin.Start, room: -1}
				if pin.RoomID != 0 {
					ri, ok := roomIdx[pin.RoomID]
					if !ok {
						return nil, fmt.Errorf("lesson %s: pin uses unknown room %d", l.Label, pin.RoomID)
					}
					okRoom := false
					for _, r := range rooms {
						if r == ri {
							okRoom = true
						}
					}
					if !okRoom {
						return nil, fmt.Errorf("lesson %s: pinned room %q is not allowed for this lesson (wrong kind or too small)", l.Label, p.Rooms[ri].Name)
					}
					ps.room = ri
				}
				ev.pin = ps
			}
			pr.events = append(pr.events, ev)
		}
	}

	totalSlots := float64(pr.D * usable)
	for i := range pr.events {
		e := &pr.events[i]
		e.base = float64(e.dur)*3 + float64(len(e.groups))*2 + 10/float64(len(e.rooms)) +
			20*float64(teacherLoad[e.teacher])/totalSlots
		if v, ok := h.Priority[p.Lessons[e.lesson].ID]; ok {
			e.base += v
		}
		if e.pin == nil {
			pr.search = append(pr.search, i)
		}
	}
	if len(h.Preferred) > 0 {
		pr.preferred = map[int]map[int]float64{}
		for lid, slots := range h.Preferred {
			li, ok := lessonIdx[lid]
			if !ok {
				continue
			}
			m := map[int]float64{}
			for _, s := range slots {
				if s.Day >= 0 && s.Day < pr.D && s.Period >= 0 && s.Period < pr.P {
					m[s.Day*pr.P+s.Period] = 3.0
				}
			}
			pr.preferred[li] = m
		}
	}
	// pins must themselves be valid, otherwise tell the human right away
	if _, err := newStateChecked(pr); err != nil {
		return nil, err
	}
	return pr, nil
}

func (pr *prepared) makeOrder(rng *rand.Rand) []int {
	order := append([]int(nil), pr.search...)
	keys := make(map[int]float64, len(order))
	for _, ei := range order {
		keys[ei] = pr.events[ei].base + rng.Float64()*2
	}
	sort.Slice(order, func(a, b int) bool { return keys[order[a]] > keys[order[b]] })
	return order
}

// ---- mutable search state (one per attempt) --------------------------------

type assignment struct{ day, start, room int } // day = -1 means not placed

type candidate struct {
	day, start, room int
	score            float64
}

type state struct {
	pr               *prepared
	tOcc, gOcc, rOcc [][]int32 // [entity][day*P+period] = slotFree | slotBlocked | event index
	gLab             [][]bool  // group has a LAB session in this slot
	tDay, gDay, lDay [][]int   // periods per day (teacher/group), sessions per day (lesson)
	tWeek            []int
	as               []assignment
	placed           int
}

func copyRows(src [][]int32) [][]int32 {
	out := make([][]int32, len(src))
	for i := range src {
		out[i] = append([]int32(nil), src[i]...)
	}
	return out
}

func newState(pr *prepared) *state {
	s, _ := newStateChecked(pr)
	return s
}

// newStateChecked builds an empty state and places the pinned sessions.
func newStateChecked(pr *prepared) (*state, error) {
	s := &state{pr: pr}
	s.tOcc, s.gOcc, s.rOcc = copyRows(pr.baseT), copyRows(pr.baseG), copyRows(pr.baseR)
	s.gLab = make([][]bool, pr.nGroups)
	for i := range s.gLab {
		s.gLab[i] = make([]bool, pr.D*pr.P)
	}
	s.tDay = make([][]int, len(pr.teacherIDs))
	for i := range s.tDay {
		s.tDay[i] = make([]int, pr.D)
	}
	s.gDay = make([][]int, pr.nGroups)
	for i := range s.gDay {
		s.gDay[i] = make([]int, pr.D)
	}
	s.lDay = make([][]int, len(pr.lessonIDs))
	for i := range s.lDay {
		s.lDay[i] = make([]int, pr.D)
	}
	s.tWeek = make([]int, len(pr.teacherIDs))
	s.as = make([]assignment, len(pr.events))
	for i := range s.as {
		s.as[i].day = -1
	}
	for ei := range pr.events {
		ev := &pr.events[ei]
		if ev.pin == nil {
			continue
		}
		room := ev.pin.room
		if room < 0 {
			room = s.firstFreeRoom(ei, ev.pin.day, ev.pin.start)
		}
		if why := s.why(ei, ev.pin.day, ev.pin.start, room); why != "" {
			return s, fmt.Errorf("lesson %s: the pin at day %d, period %d cannot be kept: %s",
				pr.lessonLabels[ev.lesson], ev.pin.day+1, ev.pin.start+1, why)
		}
		s.place(ei, candidate{day: ev.pin.day, start: ev.pin.start, room: room})
	}
	return s, nil
}

func allFree(row []int32, base, dur int) bool {
	for k := 0; k < dur; k++ {
		if row[base+k] != slotFree {
			return false
		}
	}
	return true
}

func (s *state) windowOK(ev *event, start int) bool {
	if start < 0 || start+ev.dur > s.pr.P {
		return false
	}
	for k := 0; k < ev.dur; k++ {
		if s.pr.breakP[start+k] {
			return false
		}
	}
	return true
}

func (s *state) firstFreeRoom(ei, day, start int) int {
	ev := &s.pr.events[ei]
	if day < 0 || day >= s.pr.D || !s.windowOK(ev, start) {
		return -1
	}
	base := day*s.pr.P + start
	for _, r := range ev.rooms {
		if allFree(s.rOcc[r], base, ev.dur) {
			return r
		}
	}
	return -1
}

// occRun = length of the back-to-back block that placing ev here would create.
func occRun(row []int32, base, dur, start, P int) int {
	n := dur
	for k := 1; start-k >= 0 && row[base-k] >= 0; k++ {
		n++
	}
	for k := 0; start+dur+k < P && row[base+dur+k] >= 0; k++ {
		n++
	}
	return n
}

// ruleViolation checks the institution's rules that depend on what else is
// already placed (caps per day/week, consecutive limits, lab gap...).
// "" means fine. It does NOT check clashes; see why() for the full check.
func (s *state) ruleViolation(ev *event, day, start int) string {
	pr := s.pr
	r := &pr.rules
	P := pr.P
	base := day*P + start
	if s.tDay[ev.teacher][day]+ev.dur > pr.teacherMax[ev.teacher] {
		return "the teacher's daily limit would be exceeded"
	}
	if w := pr.teacherWeek[ev.teacher]; w > 0 && s.tWeek[ev.teacher]+ev.dur > w {
		return "the teacher's weekly limit would be exceeded"
	}
	if r.MaxLessonPerDay > 0 && s.lDay[ev.lesson][day] >= r.MaxLessonPerDay {
		return "this lesson already has its maximum sessions that day"
	}
	for _, g := range ev.groups {
		if r.MaxGroupPerDay > 0 && s.gDay[g][day]+ev.dur > r.MaxGroupPerDay {
			return "a class would exceed its maximum periods per day"
		}
		if r.MaxGroupConsecutive > 0 && occRun(s.gOcc[g], base, ev.dur, start, P) > r.MaxGroupConsecutive {
			return "a class would have too many periods in a row"
		}
	}
	if r.MaxTeacherConsecutive > 0 && occRun(s.tOcc[ev.teacher], base, ev.dur, start, P) > r.MaxTeacherConsecutive {
		return "the teacher would have too many periods in a row"
	}
	if ev.lab && r.LabGap > 0 && s.labClash(ev, base, start) {
		return "labs of one class would be too close together"
	}
	return ""
}

// labClash: a lab session may not sit within LabGap periods of another lab
// session of the same (main) group on the same day. Checked in both directions.
func (s *state) labClash(ev *event, base, start int) bool {
	P := s.pr.P
	gap := s.pr.rules.LabGap
	for _, g := range ev.groups[:ev.nMain] {
		for k := 1; k <= gap; k++ {
			if start-k >= 0 && s.gLab[g][base-k] {
				return true
			}
			if start+ev.dur-1+k < P && s.gLab[g][base+ev.dur-1+k] {
				return true
			}
		}
	}
	return false
}

// why returns "" if event ei can be placed at (day,start,room) right now,
// otherwise a human-readable reason.
func (s *state) why(ei, day, start, room int) string {
	pr := s.pr
	ev := &pr.events[ei]
	if day < 0 || day >= pr.D || !s.windowOK(ev, start) {
		return "that time is outside the week or overlaps a break"
	}
	if room < 0 {
		return "no free room of the right kind at that time"
	}
	base := day*pr.P + start
	check := func(row []int32, who string) string {
		for k := 0; k < ev.dur; k++ {
			switch v := row[base+k]; {
			case v == slotBlocked:
				return who + " is unavailable then"
			case v >= 0:
				return who + " is already busy then"
			}
		}
		return ""
	}
	if m := check(s.tOcc[ev.teacher], "the teacher"); m != "" {
		return m
	}
	for _, g := range ev.groups {
		if m := check(s.gOcc[g], "a class"); m != "" {
			return m
		}
	}
	if m := check(s.rOcc[room], "the room"); m != "" {
		return m
	}
	return s.ruleViolation(ev, day, start)
}

func (s *state) place(ei int, c candidate) {
	pr := s.pr
	ev := &pr.events[ei]
	base := c.day*pr.P + c.start
	id := int32(ei)
	for k := 0; k < ev.dur; k++ {
		s.tOcc[ev.teacher][base+k] = id
		s.rOcc[c.room][base+k] = id
		for _, g := range ev.groups {
			s.gOcc[g][base+k] = id
		}
		if ev.lab {
			for _, g := range ev.groups[:ev.nMain] {
				s.gLab[g][base+k] = true
			}
		}
	}
	s.tDay[ev.teacher][c.day] += ev.dur
	s.tWeek[ev.teacher] += ev.dur
	for _, g := range ev.groups {
		s.gDay[g][c.day] += ev.dur
	}
	s.lDay[ev.lesson][c.day]++
	s.as[ei] = assignment{c.day, c.start, c.room}
	s.placed++
}

func (s *state) unplace(ei int) {
	pr := s.pr
	ev := &pr.events[ei]
	a := s.as[ei]
	base := a.day*pr.P + a.start
	for k := 0; k < ev.dur; k++ {
		s.tOcc[ev.teacher][base+k] = slotFree
		s.rOcc[a.room][base+k] = slotFree
		for _, g := range ev.groups {
			s.gOcc[g][base+k] = slotFree
		}
		if ev.lab {
			for _, g := range ev.groups[:ev.nMain] {
				s.gLab[g][base+k] = false
			}
		}
	}
	s.tDay[ev.teacher][a.day] -= ev.dur
	s.tWeek[ev.teacher] -= ev.dur
	for _, g := range ev.groups {
		s.gDay[g][a.day] -= ev.dur
	}
	s.lDay[ev.lesson][a.day]--
	s.as[ei].day = -1
	s.placed--
}

func (s *state) unplacedCount() int {
	n := 0
	for _, ei := range s.pr.search {
		if s.as[ei].day < 0 {
			n++
		}
	}
	return n
}

// candidates lists conflict-free places for event ei, best first.
func (s *state) candidates(ei int, rng *rand.Rand, limit int) []candidate {
	pr := s.pr
	ev := &pr.events[ei]
	var out []candidate
	for day := 0; day < pr.D; day++ {
		if s.tDay[ev.teacher][day]+ev.dur > pr.teacherMax[ev.teacher] {
			continue
		}
		for start := 0; start+ev.dur <= pr.P; start++ {
			if !s.windowOK(ev, start) {
				continue
			}
			base := day*pr.P + start
			if !allFree(s.tOcc[ev.teacher], base, ev.dur) {
				continue
			}
			ok := true
			for _, g := range ev.groups {
				if !allFree(s.gOcc[g], base, ev.dur) {
					ok = false
					break
				}
			}
			if !ok || s.ruleViolation(ev, day, start) != "" {
				continue
			}
			room := -1
			off := rng.Intn(len(ev.rooms))
			for k := 0; k < len(ev.rooms); k++ {
				r := ev.rooms[(off+k)%len(ev.rooms)]
				if allFree(s.rOcc[r], base, ev.dur) {
					room = r
					break
				}
			}
			if room < 0 {
				continue
			}
			out = append(out, candidate{day, start, room, s.score(ev, day, start, rng)})
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].score < out[b].score })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// score: lower is better. These are the SOFT preferences.
func (s *state) score(ev *event, day, start int, rng *rand.Rand) float64 {
	pr := s.pr
	r := &pr.rules
	sc := r.SpreadWeight * float64(s.lDay[ev.lesson][day])
	for _, g := range ev.groups {
		if s.gDay[g][day] > 0 {
			before := start > 0 && (s.gOcc[g][day*pr.P+start-1] >= 0 || pr.breakP[start-1])
			after := start+ev.dur < pr.P && (s.gOcc[g][day*pr.P+start+ev.dur] >= 0 || pr.breakP[start+ev.dur])
			if !before && !after {
				sc += r.GapWeight
			}
		}
		sc += r.BalanceWeight * float64(s.gDay[g][day])
	}
	sc += 0.2 * float64(s.tDay[ev.teacher][day])
	if pr.preferred != nil {
		sc -= pr.preferred[ev.lesson][day*pr.P+start]
	}
	return sc + rng.Float64()*1.5
}

// ---- search 1: depth-first with a small budget (exact for tiny problems) ----

type searcher struct {
	s         *state
	order     []int
	rng       *rand.Rand
	ctx       context.Context
	budget    int
	maxBranch int
	nodes     int64
	aborted   bool
}

func (x *searcher) dfs(depth int) bool {
	if depth == len(x.order) {
		return true
	}
	x.nodes++
	if x.nodes > int64(x.budget) || (x.nodes&255 == 0 && x.ctx.Err() != nil) {
		x.aborted = true
		return false
	}
	ei := x.order[depth]
	for _, c := range x.s.candidates(ei, x.rng, x.maxBranch) {
		x.s.place(ei, c)
		if x.dfs(depth + 1) {
			return true
		}
		x.s.unplace(ei)
		if x.aborted {
			return false
		}
	}
	return false
}

// Tabu memory length, in repair moves. Tuned on deliberately overloaded
// problems (rooms 100% full, teachers ~90%): short memory (3-6) solved far
// more cases, far faster, than 8-16 or longer.
const (
	tabuBase = 3
	tabuRand = 4
)

// ---- search 2: greedy placement, then repair by "kick out and re-place" -----

func (s *state) greedy(order []int, rng *rand.Rand) {
	for _, ei := range order {
		if s.as[ei].day >= 0 {
			continue
		}
		if cs := s.candidates(ei, rng, 1); len(cs) > 0 {
			s.place(ei, cs[0])
		}
	}
}

func contains(xs []int32, v int32) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

// collect adds the events occupying row[base:base+dur] to set. It returns
// false if any cell is blocked (the window can never be used).
func collect(row []int32, base, dur int, set []int32) ([]int32, bool) {
	for k := 0; k < dur; k++ {
		v := row[base+k]
		if v == slotBlocked {
			return set, false
		}
		if v >= 0 && !contains(set, v) {
			set = append(set, v)
		}
	}
	return set, true
}

// repair takes the sessions that did not fit and, one at a time, puts each in
// the place that disturbs the fewest other sessions, kicking those out so they
// can be re-placed. A tabu list stops it undoing itself. This is what turns a
// 95% timetable into a 100% one.
func (s *state) repair(ctx context.Context, rng *rand.Rand, maxIter int) int64 {
	pr := s.pr
	var pool []int
	for _, ei := range pr.search {
		if s.as[ei].day < 0 {
			pool = append(pool, ei)
		}
	}
	if len(pool) == 0 {
		return 0
	}
	W := pr.D * pr.P
	tabu := make([]int, len(pr.events)*W)
	var moves int64
	base := make([]int32, 0, 16)
	union := make([]int32, 0, 16)

	for it := 1; it <= maxIter && len(pool) > 0; it++ {
		if it&63 == 0 && ctx.Err() != nil {
			break
		}
		moves++
		pi := rng.Intn(len(pool))
		ei := pool[pi]
		ev := &pr.events[ei]

		bestCost := 1 << 30
		bd, bs, br := -1, -1, -1
		ties := 0
		for day := 0; day < pr.D; day++ {
			for start := 0; start+ev.dur <= pr.P; start++ {
				if !s.windowOK(ev, start) {
					continue
				}
				wb := day*pr.P + start
				var ok bool
				base = base[:0]
				if base, ok = collect(s.tOcc[ev.teacher], wb, ev.dur, base); !ok {
					continue
				}
				for _, g := range ev.groups {
					if base, ok = collect(s.gOcc[g], wb, ev.dur, base); !ok {
						break
					}
				}
				if !ok {
					continue
				}
				locked := false
				for _, v := range base {
					if pr.events[v].pin != nil {
						locked = true
					}
				}
				if locked {
					continue
				}
				pen := 0
				if tabu[ei*W+wb] > it {
					pen = 1000
				}
				for _, r := range ev.rooms {
					union = append(union[:0], base...)
					var ok2 bool
					if union, ok2 = collect(s.rOcc[r], wb, ev.dur, union); !ok2 {
						continue
					}
					bad := false
					for _, v := range union {
						if pr.events[v].pin != nil {
							bad = true
						}
					}
					if bad {
						continue
					}
					cost := len(union)*100 + pen
					if cost < bestCost {
						bestCost, bd, bs, br, ties = cost, day, start, r, 1
					} else if cost == bestCost {
						ties++
						if rng.Intn(ties) == 0 {
							bd, bs, br = day, start, r
						}
					}
				}
			}
		}
		if bd < 0 { // cannot be placed anywhere, whatever we move
			pool[pi] = pool[len(pool)-1]
			pool = pool[:len(pool)-1]
			continue
		}

		// kick out whoever is in the way
		wb := bd*pr.P + bs
		var evict []int32
		evict, _ = collect(s.tOcc[ev.teacher], wb, ev.dur, evict)
		for _, g := range ev.groups {
			evict, _ = collect(s.gOcc[g], wb, ev.dur, evict)
		}
		evict, _ = collect(s.rOcc[br], wb, ev.dur, evict)
		type old struct {
			ei int
			a  assignment
		}
		olds := make([]old, 0, len(evict))
		for _, v := range evict {
			olds = append(olds, old{int(v), s.as[v]})
			s.unplace(int(v))
		}
		if s.ruleViolation(ev, bd, bs) != "" { // a rule (not a clash) forbids it: undo
			for _, o := range olds {
				s.place(o.ei, candidate{o.a.day, o.a.start, o.a.room, 0})
			}
			tabu[ei*W+wb] = it + tabuBase + rng.Intn(tabuRand)
			continue
		}
		s.place(ei, candidate{bd, bs, br, 0})
		pool[pi] = pool[len(pool)-1]
		pool = pool[:len(pool)-1]
		for _, o := range olds {
			pool = append(pool, o.ei)
			tabu[o.ei*W+o.a.day*pr.P+o.a.start] = it + tabuBase + rng.Intn(tabuRand)
		}
	}
	return moves
}

// ---- explaining what could not be placed -----------------------------------

func staticFree(row []int32, base, dur int) bool {
	for k := 0; k < dur; k++ {
		if row[base+k] == slotBlocked {
			return false
		}
	}
	return true
}

func (s *state) diagnose(ei int) string {
	pr := s.pr
	ev := &pr.events[ei]
	together, roomToo := 0, 0
	for day := 0; day < pr.D; day++ {
		for start := 0; start+ev.dur <= pr.P; start++ {
			if !s.windowOK(ev, start) {
				continue
			}
			b := day*pr.P + start
			if !staticFree(pr.baseT[ev.teacher], b, ev.dur) {
				continue
			}
			ok := true
			for _, g := range ev.groups {
				if !staticFree(pr.baseG[g], b, ev.dur) {
					ok = false
				}
			}
			if !ok {
				continue
			}
			together++
			for _, r := range ev.rooms {
				if staticFree(pr.baseR[r], b, ev.dur) {
					roomToo++
					break
				}
			}
		}
	}
	switch {
	case together == 0:
		return "there is no period where the teacher and all the classes are available together (check unavailable times)"
	case roomToo == 0:
		return "no suitable room is available at the times the teacher and classes are free"
	}
	return "not enough free time: the teacher, class or rooms are already busy with other lessons (try fewer sessions, more rooms, or relax a rule)"
}

// ---- Solve -----------------------------------------------------------------

// Solve searches for a timetable. Workers run randomized attempts in parallel;
// the first complete answer wins. On timeout the best partial timetable is
// returned and Unplaced says what did not fit and why.
func Solve(ctx context.Context, p Problem, h Hints, opt Options) (Solution, error) {
	pr, err := prepare(p, h)
	if err != nil {
		return Solution{}, err
	}
	opt = opt.withDefaults(len(pr.events))

	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		winner   *state
		best     *state
		bestLeft = 1 << 30
		nodes    int64
		attempts int
	)
	finish := func(s *state, n int64) { // called with mu held
		nodes += n
		attempts++
		if left := s.unplacedCount(); left < bestLeft {
			bestLeft, best = left, s
		}
	}

	ctx, cancel := context.WithTimeout(ctx, opt.Timeout)
	defer cancel()

	if len(pr.search) == 0 {
		winner = newState(pr)
	} else {
		for w := 0; w < opt.Workers; w++ {
			wg.Add(1)
			go func(w int) {
				defer wg.Done()
				for attempt := 0; ctx.Err() == nil; attempt++ {
					rng := rand.New(rand.NewSource(opt.Seed + int64(w)*104729 + int64(attempt)*7919))
					order := pr.makeOrder(rng)

					s := newState(pr)
					x := &searcher{s: s, order: order, rng: rng, ctx: ctx, budget: opt.NodeBudget, maxBranch: opt.MaxBranch}
					if x.dfs(0) {
						mu.Lock()
						finish(s, x.nodes)
						if winner == nil {
							winner = s
							cancel()
						}
						mu.Unlock()
						return
					}

					s2 := newState(pr)
					s2.greedy(order, rng)
					moves := s2.repair(ctx, rng, opt.RepairIter)
					mu.Lock()
					finish(s2, x.nodes+moves)
					if s2.unplacedCount() == 0 && winner == nil {
						winner = s2
						cancel()
					}
					done := winner != nil
					mu.Unlock()
					if done {
						return
					}
				}
			}(w)
		}
		wg.Wait()
	}

	final := winner
	if final == nil {
		final = best
	}
	if final == nil { // timeout before any attempt finished
		final = newState(pr)
		final.greedy(pr.makeOrder(rand.New(rand.NewSource(opt.Seed))), rand.New(rand.NewSource(opt.Seed)))
	}

	sol := Solution{Seed: opt.Seed, Total: len(pr.events) + len(pr.unplaced), Nodes: nodes, Attempts: attempts}
	sol.Unplaced = append(sol.Unplaced, pr.unplaced...)
	for ei, a := range final.as {
		ev := pr.events[ei]
		if a.day < 0 {
			sol.Unplaced = append(sol.Unplaced, Unplaced{
				LessonID: pr.lessonIDs[ev.lesson], Label: pr.lessonLabels[ev.lesson],
				Session: ev.session, Reason: final.diagnose(ei),
			})
			continue
		}
		sol.Placements = append(sol.Placements, Placement{
			LessonID: pr.lessonIDs[ev.lesson], Day: a.day, Start: a.start, Duration: ev.dur,
			RoomID: pr.roomIDs[a.room], TeacherID: pr.teacherIDs[ev.teacher],
		})
	}
	sol.Complete = len(sol.Unplaced) == 0
	return sol, nil
}
