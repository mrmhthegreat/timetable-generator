package scheduler

import (
	"context"
	"fmt"
	"math/rand"
	"testing"
	"time"
)

func solve(t *testing.T, p Problem, seed int64, timeout time.Duration) Solution {
	t.Helper()
	sol, err := Solve(context.Background(), p, Hints{}, Options{Timeout: timeout, Seed: seed})
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	if errs := Check(p, sol.Placements); len(errs) > 0 {
		t.Fatalf("solver produced an INVALID timetable: %v", errs)
	}
	return sol
}

func basicProblem() Problem {
	p := Problem{
		Days:    5,
		Periods: []Period{{}, {}, {}, {Break: true}, {}, {}},
		Rooms: []Room{
			{ID: 1, Kind: "lecture"}, {ID: 2, Kind: "lecture"}, {ID: 3, Kind: "lecture"},
			{ID: 10, Kind: "lab", Capacity: 80},
		},
		Teachers: []Teacher{
			{ID: 1, Unavailable: []Slot{{Day: 0, Period: 0}}}, {ID: 2}, {ID: 3}, {ID: 4, MaxPerDay: 4},
		},
	}
	for g := int64(1); g <= 4; g++ {
		p.Groups = append(p.Groups, Group{ID: g, Strength: 30})
	}
	id := int64(1)
	for g := int64(1); g <= 4; g++ {
		for t := int64(1); t <= 4; t++ {
			p.Lessons = append(p.Lessons, Lesson{ID: id, TeacherID: t, GroupIDs: []int64{g}, RoomKind: "lecture", Sessions: 2, Duration: 1})
			id++
		}
	}
	p.Lessons = append(p.Lessons, Lesson{ID: id, TeacherID: 2, GroupIDs: []int64{1, 2}, RoomKind: "lab", Sessions: 1, Duration: 2})
	return p
}

func TestSolveFindsValidTimetable(t *testing.T) {
	p := basicProblem()
	sol := solve(t, p, 42, 5*time.Second)
	if !sol.Complete {
		t.Fatalf("expected complete timetable, unplaced: %+v", sol.Unplaced)
	}
	if m := Missing(p, sol.Placements); len(m) > 0 {
		t.Fatal(m)
	}
}

func TestImpossibleReportsUnplaced(t *testing.T) {
	p := Problem{
		Days: 1, Periods: []Period{{}},
		Rooms:    []Room{{ID: 1, Kind: "lecture"}},
		Teachers: []Teacher{{ID: 1}},
		Groups:   []Group{{ID: 1}},
		Lessons:  []Lesson{{ID: 1, TeacherID: 1, GroupIDs: []int64{1}, RoomKind: "lecture", Sessions: 3, Duration: 1}},
	}
	sol := solve(t, p, 1, time.Second)
	if sol.Complete || len(sol.Placements) != 1 || len(sol.Unplaced) != 2 {
		t.Fatalf("want 1 placed + 2 unplaced, got %d placed, %d unplaced", len(sol.Placements), len(sol.Unplaced))
	}
	if sol.Unplaced[0].Reason == "" {
		t.Fatal("unplaced sessions must say why")
	}
}

func TestNoRoomOfKind(t *testing.T) {
	p := basicProblem()
	p.Lessons[0].RoomKind = "gym"
	sol := solve(t, p, 7, 3*time.Second)
	if sol.Complete || len(sol.Unplaced) == 0 {
		t.Fatal("expected unplaced sessions for missing room kind")
	}
}

// Retake: group B must be FREE whenever A's lesson runs.
func TestRetakeBlocksRetakingGroup(t *testing.T) {
	p := Problem{
		Days: 1, Periods: []Period{{}, {}},
		Rooms:    []Room{{ID: 1, Kind: "lecture"}, {ID: 2, Kind: "lecture"}},
		Teachers: []Teacher{{ID: 1}, {ID: 2}},
		Groups:   []Group{{ID: 1}, {ID: 2}},
		Lessons: []Lesson{
			{ID: 1, TeacherID: 1, GroupIDs: []int64{1}, RetakeGroupIDs: []int64{2}, RoomKind: "lecture", Sessions: 1, Duration: 1},
			{ID: 2, TeacherID: 2, GroupIDs: []int64{2}, RoomKind: "lecture", Sessions: 1, Duration: 1},
		},
	}
	sol := solve(t, p, 3, 3*time.Second)
	if !sol.Complete || sol.Placements[0].Start == sol.Placements[1].Start {
		t.Fatalf("complete=%v placements=%+v", sol.Complete, sol.Placements)
	}
}

func TestRetakeCapacityCountsExtraStudents(t *testing.T) {
	p := Problem{
		Days: 1, Periods: []Period{{}},
		Rooms:    []Room{{ID: 1, Kind: "lecture", Capacity: 35}},
		Teachers: []Teacher{{ID: 1}},
		Groups:   []Group{{ID: 1, Strength: 30}, {ID: 2}},
		Lessons: []Lesson{{ID: 1, TeacherID: 1, GroupIDs: []int64{1}, RetakeGroupIDs: []int64{2},
			RetakeStudents: 10, RoomKind: "lecture", Sessions: 1, Duration: 1}},
	}
	sol := solve(t, p, 1, time.Second)
	if sol.Complete || len(sol.Unplaced) != 1 {
		t.Fatal("30 + 10 retake students should not fit a 35-seat room")
	}
}

func TestLabGap(t *testing.T) {
	p := Problem{
		Days: 1, Periods: []Period{{}, {}, {}, {}}, Rules: Rules{LabGap: 1},
		Rooms:    []Room{{ID: 1, Kind: "lab"}, {ID: 2, Kind: "lab"}},
		Teachers: []Teacher{{ID: 1}, {ID: 2}},
		Groups:   []Group{{ID: 1}},
		Lessons: []Lesson{
			{ID: 1, TeacherID: 1, GroupIDs: []int64{1}, RoomKind: "lab", IsLab: true, Sessions: 1, Duration: 1},
			{ID: 2, TeacherID: 2, GroupIDs: []int64{1}, RoomKind: "lab", IsLab: true, Sessions: 1, Duration: 1},
		},
	}
	for seed := int64(1); seed <= 20; seed++ {
		sol := solve(t, p, seed, 2*time.Second)
		if !sol.Complete {
			t.Fatalf("seed %d: unplaced=%v", seed, sol.Unplaced)
		}
		d := sol.Placements[0].Start - sol.Placements[1].Start
		if d < 0 {
			d = -d
		}
		if d < 2 {
			t.Fatalf("seed %d: labs only %d apart", seed, d)
		}
	}
}

func TestCheckCatchesProblems(t *testing.T) {
	p := Problem{
		Days: 1, Periods: []Period{{}, {}, {}}, Rules: Rules{LabGap: 1},
		Rooms:    []Room{{ID: 1, Kind: "lab"}, {ID: 2, Kind: "lab"}},
		Teachers: []Teacher{{ID: 1}, {ID: 2}},
		Groups:   []Group{{ID: 1}},
		Lessons: []Lesson{
			{ID: 1, TeacherID: 1, GroupIDs: []int64{1}, RoomKind: "lab", IsLab: true},
			{ID: 2, TeacherID: 2, GroupIDs: []int64{1}, RoomKind: "lab", IsLab: true},
		},
	}
	adjacent := []Placement{
		{LessonID: 1, Day: 0, Start: 0, Duration: 1, RoomID: 1, TeacherID: 1},
		{LessonID: 2, Day: 0, Start: 1, Duration: 1, RoomID: 2, TeacherID: 2},
	}
	if len(Check(p, adjacent)) == 0 {
		t.Fatal("adjacent labs should be reported")
	}
	clash := []Placement{
		{LessonID: 1, Day: 0, Start: 0, Duration: 1, RoomID: 1, TeacherID: 1},
		{LessonID: 2, Day: 0, Start: 0, Duration: 1, RoomID: 2, TeacherID: 2},
	}
	if len(Check(p, clash)) == 0 {
		t.Fatal("same class twice at once should be reported")
	}
}

func TestPrecheck(t *testing.T) {
	p := Problem{
		Days: 1, Periods: []Period{{}, {}},
		Rooms:    []Room{{ID: 1, Kind: "lecture"}},
		Teachers: []Teacher{{ID: 1, Name: "Ms Khan"}},
		Groups:   []Group{{ID: 1, Name: "6-A"}},
		Lessons:  []Lesson{{ID: 1, Label: "MATH", TeacherID: 1, GroupIDs: []int64{1}, RoomKind: "lecture", Sessions: 3, Duration: 1}},
	}
	if !HasErrors(Precheck(p)) {
		t.Fatal("3 periods of demand in a 2-period week must be an error")
	}
	p.Lessons[0].Sessions = 1
	if HasErrors(Precheck(p)) {
		t.Fatal("feasible problem flagged as error")
	}
}

// ---- new dynamic rules -------------------------------------------------------

func TestUnavailableRoomTeacherGroup(t *testing.T) {
	p := Problem{
		Days: 1, Periods: []Period{{}, {}, {}},
		Rooms:    []Room{{ID: 1, Kind: "lecture", Unavailable: []Slot{{0, 0}}}},
		Teachers: []Teacher{{ID: 1, Unavailable: []Slot{{0, 1}}}},
		Groups:   []Group{{ID: 1}},
		Lessons:  []Lesson{{ID: 1, TeacherID: 1, GroupIDs: []int64{1}, RoomKind: "lecture", Sessions: 1, Duration: 1}},
	}
	for seed := int64(1); seed <= 10; seed++ {
		sol := solve(t, p, seed, time.Second)
		if !sol.Complete || sol.Placements[0].Start != 2 {
			t.Fatalf("only period 3 is possible, got %+v (unplaced %v)", sol.Placements, sol.Unplaced)
		}
	}
	p.Groups[0].Unavailable = []Slot{{0, 2}}
	sol := solve(t, p, 1, time.Second)
	if sol.Complete || len(sol.Unplaced) != 1 {
		t.Fatal("nothing should fit now")
	}
	if sol.Unplaced[0].Reason == "" {
		t.Fatal("expected a reason")
	}
}

func TestFixedRoom(t *testing.T) {
	p := Problem{
		Days: 1, Periods: []Period{{}, {}},
		Rooms:    []Room{{ID: 1, Kind: "lecture"}, {ID: 2, Kind: "lecture"}, {ID: 3, Kind: "hall"}},
		Teachers: []Teacher{{ID: 1}},
		Groups:   []Group{{ID: 1}},
		Lessons:  []Lesson{{ID: 1, TeacherID: 1, GroupIDs: []int64{1}, RoomKind: "lecture", FixedRoomID: 3, Sessions: 2, Duration: 1}},
	}
	sol := solve(t, p, 1, time.Second)
	if !sol.Complete {
		t.Fatal(sol.Unplaced)
	}
	for _, pl := range sol.Placements {
		if pl.RoomID != 3 {
			t.Fatalf("fixed room ignored: %+v", pl)
		}
	}
}

func TestPins(t *testing.T) {
	p := basicProblem()
	p.Lessons[0].Pins = []Pin{{Day: 2, Start: 4, RoomID: 3}}
	for seed := int64(1); seed <= 5; seed++ {
		sol := solve(t, p, seed, 5*time.Second)
		if !sol.Complete {
			t.Fatal(sol.Unplaced)
		}
		found := false
		for _, pl := range sol.Placements {
			if pl.LessonID == p.Lessons[0].ID && pl.Day == 2 && pl.Start == 4 && pl.RoomID == 3 {
				found = true
			}
		}
		if !found {
			t.Fatalf("seed %d: pinned session moved", seed)
		}
	}
	// a pin that cannot be kept is reported up front, with a reason
	bad := basicProblem()
	bad.Lessons[0].Pins = []Pin{{Day: 0, Start: 3}} // period 3 is the break
	if _, err := Solve(context.Background(), bad, Hints{}, Options{Timeout: time.Second}); err == nil {
		t.Fatal("pin on a break should be rejected")
	}
	bad = basicProblem()
	bad.Lessons[0].Pins = []Pin{{Day: 0, Start: 0}}
	bad.Lessons[1].Pins = []Pin{{Day: 0, Start: 0}} // same class (group 1) twice
	if _, err := Solve(context.Background(), bad, Hints{}, Options{Timeout: time.Second}); err == nil {
		t.Fatal("two pins clashing should be rejected")
	}
}

func TestMaxGroupPerDayAndLessonPerDay(t *testing.T) {
	p := Problem{
		Days: 3, Periods: []Period{{}, {}, {}, {}},
		Rules:    Rules{MaxGroupPerDay: 2, MaxLessonPerDay: 1},
		Rooms:    []Room{{ID: 1, Kind: "lecture"}, {ID: 2, Kind: "lecture"}},
		Teachers: []Teacher{{ID: 1}, {ID: 2}},
		Groups:   []Group{{ID: 1}},
		Lessons: []Lesson{
			{ID: 1, TeacherID: 1, GroupIDs: []int64{1}, RoomKind: "lecture", Sessions: 3, Duration: 1},
			{ID: 2, TeacherID: 2, GroupIDs: []int64{1}, RoomKind: "lecture", Sessions: 3, Duration: 1},
		},
	}
	for seed := int64(1); seed <= 10; seed++ {
		sol := solve(t, p, seed, 3*time.Second)
		if !sol.Complete {
			t.Fatalf("seed %d: %v", seed, sol.Unplaced)
		}
	}
	p.Rules.MaxGroupPerDay = 1 // 3 days x 1 period = 3 < 6 needed
	sol := solve(t, p, 1, time.Second)
	if sol.Complete {
		t.Fatal("cannot fit 6 periods into 3 days at 1 per day")
	}
}

func TestConsecutiveLimits(t *testing.T) {
	p := Problem{
		Days: 1, Periods: []Period{{}, {}, {}, {}, {}},
		Rules:    Rules{MaxGroupConsecutive: 2},
		Rooms:    []Room{{ID: 1, Kind: "lecture"}, {ID: 2, Kind: "lecture"}},
		Teachers: []Teacher{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4}},
		Groups:   []Group{{ID: 1}},
		Lessons: []Lesson{
			{ID: 1, TeacherID: 1, GroupIDs: []int64{1}, RoomKind: "lecture", Sessions: 1, Duration: 1},
			{ID: 2, TeacherID: 2, GroupIDs: []int64{1}, RoomKind: "lecture", Sessions: 1, Duration: 1},
			{ID: 3, TeacherID: 3, GroupIDs: []int64{1}, RoomKind: "lecture", Sessions: 1, Duration: 1},
			{ID: 4, TeacherID: 4, GroupIDs: []int64{1}, RoomKind: "lecture", Sessions: 1, Duration: 1},
		},
	}
	for seed := int64(1); seed <= 15; seed++ {
		sol := solve(t, p, seed, 2*time.Second)
		if !sol.Complete {
			t.Fatalf("seed %d: %v", seed, sol.Unplaced)
		}
	}
}

func TestTeacherWeeklyLimit(t *testing.T) {
	p := Problem{
		Days: 2, Periods: []Period{{}, {}},
		Rooms:    []Room{{ID: 1, Kind: "lecture"}},
		Teachers: []Teacher{{ID: 1, MaxPerWeek: 3}},
		Groups:   []Group{{ID: 1}, {ID: 2}},
		Lessons: []Lesson{
			{ID: 1, TeacherID: 1, GroupIDs: []int64{1}, RoomKind: "lecture", Sessions: 2, Duration: 1},
			{ID: 2, TeacherID: 1, GroupIDs: []int64{2}, RoomKind: "lecture", Sessions: 2, Duration: 1},
		},
	}
	sol := solve(t, p, 1, time.Second)
	if sol.Complete || len(sol.Placements) != 3 {
		t.Fatalf("a teacher limited to 3 periods can only teach 3 of 4: %d placed", len(sol.Placements))
	}
}

// ---- strength tests ----------------------------------------------------------

// planted builds a problem that is guaranteed solvable (we construct a valid
// timetable first, then forget it). The solver must find *a* solution.
func planted(seed int64, days, periods, breakAt, groups, teachers, rooms int, fill float64) Problem {
	rng := rand.New(rand.NewSource(seed))
	P := make([]Period, periods)
	if breakAt >= 0 {
		P[breakAt].Break = true
	}
	p := Problem{Days: days, Periods: P}
	for r := 0; r < rooms; r++ {
		p.Rooms = append(p.Rooms, Room{ID: int64(r + 1), Name: fmt.Sprintf("R%d", r+1), Kind: "lecture"})
	}
	for t := 0; t < teachers; t++ {
		p.Teachers = append(p.Teachers, Teacher{ID: int64(t + 1), Name: fmt.Sprintf("T%d", t+1)})
	}
	tBusy := map[[3]int]bool{}
	rBusy := map[[3]int]bool{}
	type sk struct{ g, s, t, dur int }
	count := map[sk]int{}
	var order []sk
	const subjects = 8
	for g := 0; g < groups; g++ {
		p.Groups = append(p.Groups, Group{ID: int64(g + 1), Name: fmt.Sprintf("G%d", g+1)})
		teacherOf := make([]int, subjects)
		for s := range teacherOf {
			teacherOf[s] = rng.Intn(teachers)
		}
		for d := 0; d < days; d++ {
			for per := 0; per < periods; per++ {
				if P[per].Break || rng.Float64() > fill {
					continue
				}
				dur := 1
				if per+1 < periods && !P[per+1].Break && rng.Float64() < 0.25 {
					dur = 2
				}
				for try := 0; try < 6; try++ {
					s := rng.Intn(subjects)
					t := teacherOf[s]
					room := -1
					okT := true
					for k := 0; k < dur; k++ {
						if tBusy[[3]int{t, d, per + k}] {
							okT = false
						}
					}
					if !okT {
						continue
					}
					for r := 0; r < rooms; r++ {
						free := true
						for k := 0; k < dur; k++ {
							if rBusy[[3]int{r, d, per + k}] {
								free = false
							}
						}
						if free {
							room = r
							break
						}
					}
					if room < 0 {
						continue
					}
					for k := 0; k < dur; k++ {
						tBusy[[3]int{t, d, per + k}] = true
						rBusy[[3]int{room, d, per + k}] = true
					}
					key := sk{g, s, t, dur}
					if count[key] == 0 {
						order = append(order, key)
					}
					count[key]++
					per += dur - 1
					break
				}
			}
		}
	}
	for i, k := range order {
		p.Lessons = append(p.Lessons, Lesson{
			ID: int64(i + 1), Label: fmt.Sprintf("G%d-S%d", k.g+1, k.s), TeacherID: int64(k.t + 1),
			GroupIDs: []int64{int64(k.g + 1)}, RoomKind: "lecture", Sessions: count[k], Duration: k.dur,
		})
	}
	return p
}

func TestPlantedUniversityScale(t *testing.T) {
	// 24 classes, 5 days x 7 periods (1 break), 30 teachers, 14 rooms: a big department.
	for seed := int64(1); seed <= 6; seed++ {
		p := planted(seed, 5, 7, 3, 24, 30, 14, 0.9)
		start := time.Now()
		sol := solve(t, p, seed, 20*time.Second)
		t.Logf("seed %d: %d sessions, complete=%v unplaced=%d in %v (attempts %d)",
			seed, sol.Total, sol.Complete, len(sol.Unplaced), time.Since(start).Round(time.Millisecond), sol.Attempts)
		if !sol.Complete {
			t.Fatalf("seed %d: a solvable problem was not solved; unplaced %d of %d", seed, len(sol.Unplaced), sol.Total)
		}
	}
}

func TestPlantedTight(t *testing.T) {
	// very tight: few teachers, few rooms, nearly full weeks
	for seed := int64(11); seed <= 14; seed++ {
		p := planted(seed, 5, 6, -1, 16, 16, 9, 0.97)
		sol := solve(t, p, seed, 25*time.Second)
		t.Logf("seed %d: %d sessions, complete=%v unplaced=%d (attempts %d)", seed, sol.Total, sol.Complete, len(sol.Unplaced), sol.Attempts)
		if !sol.Complete {
			t.Fatalf("seed %d: unplaced %d of %d", seed, len(sol.Unplaced), sol.Total)
		}
	}
}

// The hardest case we know: rooms 100% full, teachers ~90% loaded. This is
// what the repair step was tuned on; keep it as a regression test.
func TestPlantedOverloaded(t *testing.T) {
	for seed := int64(1); seed <= 4; seed++ {
		p := planted(seed, 5, 6, -1, 20, 10, 9, 1.0)
		sol := solve(t, p, seed, 25*time.Second)
		t.Logf("seed %d: %d sessions, complete=%v unplaced=%d", seed, sol.Total, sol.Complete, len(sol.Unplaced))
		if !sol.Complete {
			t.Fatalf("seed %d: unplaced %d of %d", seed, len(sol.Unplaced), sol.Total)
		}
	}
}

// Fuzz: random problems with random rules. Whatever the solver returns -
// complete or not - it must NEVER break a hard rule.
func TestFuzzSolverNeverBreaksRules(t *testing.T) {
	for seed := int64(1); seed <= 40; seed++ {
		rng := rand.New(rand.NewSource(seed))
		p := Problem{Days: 2 + rng.Intn(4), Rules: Rules{
			LabGap:                rng.Intn(2),
			MaxGroupPerDay:        []int{0, 0, 3, 4}[rng.Intn(4)],
			MaxGroupConsecutive:   []int{0, 0, 2, 3}[rng.Intn(4)],
			MaxTeacherConsecutive: []int{0, 0, 2, 3}[rng.Intn(4)],
			MaxLessonPerDay:       rng.Intn(3),
		}}
		np := 3 + rng.Intn(5)
		for i := 0; i < np; i++ {
			p.Periods = append(p.Periods, Period{Break: i == np/2 && rng.Intn(2) == 0})
		}
		for i := 0; i < 2+rng.Intn(4); i++ {
			k := "lecture"
			if i%3 == 0 {
				k = "lab"
			}
			r := Room{ID: int64(i + 1), Kind: k, Capacity: []int{0, 0, 40}[rng.Intn(3)]}
			if rng.Intn(4) == 0 {
				r.Unavailable = []Slot{{rng.Intn(p.Days), rng.Intn(np)}}
			}
			p.Rooms = append(p.Rooms, r)
		}
		for i := 0; i < 2+rng.Intn(5); i++ {
			tc := Teacher{ID: int64(i + 1), MaxPerDay: []int{0, 0, 3}[rng.Intn(3)], MaxPerWeek: []int{0, 0, 9}[rng.Intn(3)]}
			if rng.Intn(3) == 0 {
				tc.Unavailable = []Slot{{rng.Intn(p.Days), rng.Intn(np)}, {rng.Intn(p.Days), rng.Intn(np)}}
			}
			p.Teachers = append(p.Teachers, tc)
		}
		for i := 0; i < 2+rng.Intn(4); i++ {
			g := Group{ID: int64(i + 1), Strength: 10 + rng.Intn(35)}
			if rng.Intn(4) == 0 {
				g.Unavailable = []Slot{{rng.Intn(p.Days), rng.Intn(np)}}
			}
			p.Groups = append(p.Groups, g)
		}
		for i := 0; i < 4+rng.Intn(10); i++ {
			l := Lesson{ID: int64(i + 1), Label: fmt.Sprintf("L%d", i+1), TeacherID: int64(1 + rng.Intn(len(p.Teachers))),
				RoomKind: "lecture", Sessions: 1 + rng.Intn(3), Duration: 1 + rng.Intn(2)}
			l.GroupIDs = []int64{int64(1 + rng.Intn(len(p.Groups)))}
			if rng.Intn(5) == 0 {
				g2 := int64(1 + rng.Intn(len(p.Groups)))
				if g2 != l.GroupIDs[0] {
					l.GroupIDs = append(l.GroupIDs, g2)
				}
			}
			if rng.Intn(5) == 0 {
				g3 := int64(1 + rng.Intn(len(p.Groups)))
				dup := false
				for _, x := range l.GroupIDs {
					if x == g3 {
						dup = true
					}
				}
				if !dup {
					l.RetakeGroupIDs, l.RetakeStudents = []int64{g3}, rng.Intn(10)
				}
			}
			if rng.Intn(4) == 0 {
				l.IsLab, l.RoomKind = true, "lab"
			}
			p.Lessons = append(p.Lessons, l)
		}
		sol, err := Solve(context.Background(), p, Hints{}, Options{Timeout: 400 * time.Millisecond, Seed: seed, Workers: 2})
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if errs := Check(p, sol.Placements); len(errs) > 0 {
			t.Fatalf("seed %d: solver broke a rule: %v", seed, errs)
		}
		if sol.Complete {
			if m := Missing(p, sol.Placements); len(m) > 0 {
				t.Fatalf("seed %d: Complete but sessions missing: %v", seed, m)
			}
		}
		if got := len(sol.Placements) + len(sol.Unplaced); got != sol.Total {
			t.Fatalf("seed %d: placed+unplaced=%d but total=%d", seed, got, sol.Total)
		}
	}
}

func TestReproducibleWithOneWorker(t *testing.T) {
	p := planted(5, 5, 6, 2, 8, 10, 6, 0.8)
	a, _ := Solve(context.Background(), p, Hints{}, Options{Timeout: 5 * time.Second, Seed: 99, Workers: 1})
	b, _ := Solve(context.Background(), p, Hints{}, Options{Timeout: 5 * time.Second, Seed: 99, Workers: 1})
	if fmt.Sprint(a.Placements) != fmt.Sprint(b.Placements) {
		t.Fatal("same seed + one worker should give the same timetable")
	}
}

// ---- hand editing helpers ----------------------------------------------------

func TestViolationKinds(t *testing.T) {
	p := Problem{
		Days: 1, Periods: []Period{{}, {}, {}}, Rules: Rules{MaxGroupConsecutive: 1},
		Rooms:    []Room{{ID: 1, Kind: "lecture"}, {ID: 2, Kind: "lecture"}},
		Teachers: []Teacher{{ID: 1}, {ID: 2}},
		Groups:   []Group{{ID: 1}},
		Lessons: []Lesson{
			{ID: 1, TeacherID: 1, GroupIDs: []int64{1}, RoomKind: "lecture"},
			{ID: 2, TeacherID: 2, GroupIDs: []int64{1}, RoomKind: "lecture"},
		},
	}
	// same class twice at once = a clash; back-to-back = only a policy
	clash := []Placement{{LessonID: 1, Day: 0, Start: 0, Duration: 1, RoomID: 1, TeacherID: 1}, {LessonID: 2, Day: 0, Start: 0, Duration: 1, RoomID: 2, TeacherID: 2}}
	rule := []Placement{{LessonID: 1, Day: 0, Start: 0, Duration: 1, RoomID: 1, TeacherID: 1}, {LessonID: 2, Day: 0, Start: 1, Duration: 1, RoomID: 2, TeacherID: 2}}
	kinds := func(vs []Violation) map[string]bool {
		m := map[string]bool{}
		for _, v := range vs {
			m[v.Kind] = true
		}
		return m
	}
	if k := kinds(CheckDetailed(p, clash)); !k[KindClash] {
		t.Fatalf("double booking must be a clash: %v", k)
	}
	if k := kinds(CheckDetailed(p, rule)); !k[KindPolicy] || k[KindClash] {
		t.Fatalf("too many in a row must be policy only: %v", k)
	}
	// Diff reports only what the edit breaks
	ok := []Placement{{LessonID: 1, Day: 0, Start: 0, Duration: 1, RoomID: 1, TeacherID: 1}, {LessonID: 2, Day: 0, Start: 2, Duration: 1, RoomID: 2, TeacherID: 2}}
	if d := Diff(p, ok, rule); len(d) != 1 || d[0].Kind != KindPolicy {
		t.Fatalf("%+v", d)
	}
	if d := Diff(p, rule, rule); len(d) != 0 {
		t.Fatalf("an old problem must not count as new: %+v", d)
	}
}

// Alternatives must offer a day/period exactly when SOME room makes the move clash-free.
func TestAlternativesMatchBruteForce(t *testing.T) {
	p := planted(3, 5, 6, 2, 8, 10, 6, 0.7)
	p.Rules = Rules{MaxLessonPerDay: 1, MaxGroupConsecutive: 3}
	sol := solve(t, p, 3, 10*time.Second)
	if !sol.Complete {
		t.Skip("could not build the base timetable")
	}
	pls := sol.Placements
	checked := 0
	for idx := 0; idx < len(pls) && checked < 12; idx += len(pls)/12 + 1 {
		checked++
		offered := map[[2]int]Option{}
		for _, o := range Alternatives(p, pls, idx) {
			offered[[2]int{o.Day, o.Start}] = o
			// every offered option, applied, must really be clash-free
			trial := append([]Placement(nil), pls...)
			trial[idx].Day, trial[idx].Start, trial[idx].RoomID = o.Day, o.Start, o.RoomID
			for _, v := range Diff(p, pls, trial) {
				if v.Kind == KindClash {
					t.Fatalf("entry %d offered %+v but it clashes: %s", idx, o, v.Message)
				}
			}
		}
		// completeness: try every room by brute force
		cur := pls[idx]
		for day := 0; day < p.Days; day++ {
			for start := 0; start+cur.Duration <= len(p.Periods); start++ {
				if day == cur.Day && start == cur.Start {
					continue
				}
				possible := false
				for _, rm := range p.Rooms {
					trial := append([]Placement(nil), pls...)
					trial[idx].Day, trial[idx].Start, trial[idx].RoomID = day, start, rm.ID
					clash := false
					for _, v := range Diff(p, pls, trial) {
						if v.Kind == KindClash {
							clash = true
						}
					}
					if !clash {
						possible = true
					}
				}
				_, got := offered[[2]int{day, start}]
				if possible && !got {
					t.Fatalf("entry %d: day %d period %d works with some room but was not offered", idx, day, start)
				}
				if !possible && got {
					t.Fatalf("entry %d: day %d period %d offered but no room works", idx, day, start)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("nothing checked")
	}
}
