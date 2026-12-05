package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"time"

	"github.com/mrmhthegreat/timetable-generator/internal/scheduler"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

// Generator turns an institution's data into a timetable run.
type Generator struct {
	Store *store.Store
	// AI is optional. nil = no AI. It is only used when a run asks for it
	// (use_ai) and it can never break a rule: see scheduler.Advisor.
	AI scheduler.Advisor
}

type Request struct {
	Seed           int64 `json:"seed"`            // same seed + workers=1 = same timetable
	TimeoutSeconds int   `json:"timeout_seconds"` // default 20
	Workers        int   `json:"workers"`         // default = CPU count
	Force          bool  `json:"force"`           // run even if the pre-check found errors
	UseAI          bool  `json:"use_ai"`          // ask the configured AI for hints / an explanation
}

// PrecheckError: the data cannot possibly fit. The API answers 422 with the issues.
type PrecheckError struct{ Issues []scheduler.Issue }

func (e *PrecheckError) Error() string { return "timetable cannot be generated: fix the listed issues" }

type ReasonGroup struct {
	Reason  string   `json:"reason"`
	Count   int      `json:"count"`
	Lessons []string `json:"lessons"` // a few examples
}

type AIInfo struct {
	Used   bool            `json:"used"`
	Hints  int             `json:"hints_applied"`
	Advice json.RawMessage `json:"advice,omitempty"`
	Error  string          `json:"error,omitempty"`
}

type Report struct {
	Precheck []scheduler.Issue    `json:"precheck,omitempty"`
	Unplaced []scheduler.Unplaced `json:"unplaced"`
	Summary  []ReasonGroup        `json:"summary,omitempty"` // unplaced sessions grouped by reason (no AI needed)
	Nodes    int64                `json:"nodes"`
	Attempts int                  `json:"attempts"`
	AI       *AIInfo              `json:"ai,omitempty"`
}

// Summarize groups unplaced sessions by reason, biggest group first.
func Summarize(un []scheduler.Unplaced) []ReasonGroup {
	idx := map[string]*ReasonGroup{}
	var order []string
	for _, u := range un {
		g := idx[u.Reason]
		if g == nil {
			g = &ReasonGroup{Reason: u.Reason}
			idx[u.Reason] = g
			order = append(order, u.Reason)
		}
		g.Count++
		if len(g.Lessons) < 5 && u.Label != "" {
			g.Lessons = append(g.Lessons, u.Label)
		}
	}
	out := make([]ReasonGroup, 0, len(order))
	for _, r := range order {
		out = append(out, *idx[r])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	return out
}

func (g *Generator) create(ctx context.Context, instID int64, req Request) (store.Run, scheduler.Problem, []scheduler.Issue, Request, error) {
	prob, err := g.LoadProblem(ctx, instID)
	if err != nil {
		return store.Run{}, prob, nil, req, err
	}
	issues := scheduler.Precheck(prob)
	if scheduler.HasErrors(issues) && !req.Force {
		return store.Run{}, prob, issues, req, &PrecheckError{Issues: issues}
	}
	if req.Seed == 0 {
		req.Seed = time.Now().UnixNano()
	}
	params, _ := json.Marshal(req)
	run, err := g.Store.CreateRun(ctx, instID, req.Seed, params)
	return run, prob, issues, req, err
}

// Start begins generating in the background. Poll the run's status.
func (g *Generator) Start(ctx context.Context, instID int64, req Request) (store.Run, error) {
	run, prob, issues, req, err := g.create(ctx, instID, req)
	if err != nil {
		return store.Run{}, err
	}
	go g.execute(run, req, prob, issues)
	return run, nil
}

// GenerateSync generates and waits (used by the command line and tests).
func (g *Generator) GenerateSync(ctx context.Context, instID int64, req Request) (store.Run, error) {
	run, prob, issues, req, err := g.create(ctx, instID, req)
	if err != nil {
		return store.Run{}, err
	}
	g.execute(run, req, prob, issues)
	return g.Store.GetRun(ctx, run.ID)
}

func (g *Generator) execute(run store.Run, req Request, prob scheduler.Problem, issues []scheduler.Issue) {
	ctx := context.Background()
	fail := func(err error) {
		log.Printf("run %d failed: %v", run.ID, err)
		_ = g.Store.FinishRun(ctx, run.ID, "failed", 0, 0, nil, err.Error(), nil)
	}
	_ = g.Store.SetRunStatus(ctx, run.ID, "running")

	adv := scheduler.Advisor(scheduler.NoopAdvisor{})
	info := &AIInfo{}
	if req.UseAI && g.AI != nil {
		adv, info.Used = g.AI, true
	} else if req.UseAI {
		info.Error = "use_ai was requested but no AI is configured (set AI_PROVIDER=ollama)"
	}

	var hints scheduler.Hints
	if info.Used {
		hctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		h, err := adv.Hints(hctx, prob)
		cancel()
		if err != nil {
			log.Printf("run %d: AI hints ignored: %v", run.ID, err)
			info.Error = "hints: " + err.Error()
		} else {
			hints = h
			info.Hints = len(h.Priority) + len(h.Preferred)
		}
	}

	sol, err := scheduler.Solve(ctx, prob, hints, scheduler.Options{
		Timeout: time.Duration(req.TimeoutSeconds) * time.Second,
		Workers: req.Workers,
		Seed:    req.Seed,
	})
	if err != nil {
		fail(err)
		return
	}
	// A safety net: whatever happened above, never save an invalid timetable.
	if errs := scheduler.Check(prob, sol.Placements); len(errs) > 0 {
		fail(fmt.Errorf("internal error: generated timetable broke a rule: %v", errs[0]))
		return
	}

	if info.Used && !sol.Complete {
		ectx, cancel := context.WithTimeout(ctx, 45*time.Second)
		adviceJSON, err := adv.Explain(ectx, prob, sol)
		cancel()
		if err != nil {
			log.Printf("run %d: AI explanation ignored: %v", run.ID, err)
			if info.Error == "" {
				info.Error = "explain: " + err.Error()
			}
		} else {
			info.Advice = adviceJSON
		}
	}
	rep := Report{Precheck: issues, Unplaced: sol.Unplaced, Summary: Summarize(sol.Unplaced), Nodes: sol.Nodes, Attempts: sol.Attempts}
	if req.UseAI {
		rep.AI = info
	}
	if rep.Unplaced == nil {
		rep.Unplaced = []scheduler.Unplaced{}
	}
	repJSON, _ := json.Marshal(rep)

	entries := make([]store.Entry, 0, len(sol.Placements))
	for _, p := range sol.Placements {
		entries = append(entries, store.Entry{LessonID: p.LessonID, Day: p.Day, Start: p.Start, Duration: p.Duration,
			RoomID: p.RoomID, TeacherID: p.TeacherID, Source: "solver"})
	}
	status := "done"
	if !sol.Complete {
		status = "partial"
	}
	if err := g.Store.FinishRun(ctx, run.ID, status, len(sol.Placements), sol.Total, repJSON, "", entries); err != nil {
		fail(err)
	}
}

// LoadProblem turns the stored data into the engine's plain structs.
// Day d = position d in the institution's working_days; period p = period idx.
func (g *Generator) LoadProblem(ctx context.Context, instID int64) (scheduler.Problem, error) {
	var p scheduler.Problem
	st := g.Store
	inst, err := st.GetInstitution(ctx, instID)
	if err != nil {
		return p, err
	}
	p.Days = len(inst.WorkingDays)
	p.Rules = inst.Rules

	periods, err := st.ListPeriods(ctx, instID)
	if err != nil {
		return p, err
	}
	if len(periods) == 0 {
		return p, &PrecheckError{Issues: []scheduler.Issue{{Severity: "error", Message: "no bell schedule yet: set the periods first (PUT /institutions/:id/periods)"}}}
	}
	for _, per := range periods {
		p.Periods = append(p.Periods, scheduler.Period{Break: per.IsBreak})
	}

	un, err := st.ListUnavailable(ctx, instID)
	if err != nil {
		return p, err
	}
	slots := map[string]map[int64][]scheduler.Slot{"teacher": {}, "room": {}, "group": {}}
	for _, u := range un {
		slots[u.Kind][u.RefID] = append(slots[u.Kind][u.RefID], scheduler.Slot{Day: u.Day, Period: u.Period})
	}

	rooms, err := st.ListRooms(ctx, instID)
	if err != nil {
		return p, err
	}
	for _, r := range rooms {
		p.Rooms = append(p.Rooms, scheduler.Room{ID: r.ID, Name: r.Name, Kind: r.Kind, Capacity: r.Capacity, Unavailable: slots["room"][r.ID]})
	}
	teachers, err := st.ListTeachers(ctx, instID)
	if err != nil {
		return p, err
	}
	shared, err := g.busyElsewhere(ctx, instID, inst, periods, teachers)
	if err != nil {
		return p, err
	}
	for _, t := range teachers {
		un := append(append([]scheduler.Slot{}, slots["teacher"][t.ID]...), shared[t.ID]...)
		p.Teachers = append(p.Teachers, scheduler.Teacher{ID: t.ID, Name: t.Name, MaxPerDay: t.MaxPerDay, MaxPerWeek: t.MaxPerWeek, Unavailable: un})
	}
	groups, err := st.ListGroups(ctx, instID)
	if err != nil {
		return p, err
	}
	groupName := map[int64]string{}
	for _, gr := range groups {
		groupName[gr.ID] = gr.Name
		p.Groups = append(p.Groups, scheduler.Group{ID: gr.ID, Name: gr.Name, Strength: gr.Strength, Unavailable: slots["group"][gr.ID]})
	}
	subjects, err := st.ListSubjects(ctx, instID)
	if err != nil {
		return p, err
	}
	subjectCode := map[int64]string{}
	for _, s := range subjects {
		subjectCode[s.ID] = s.Code
	}
	lessons, err := st.ListLessons(ctx, instID)
	if err != nil {
		return p, err
	}
	for _, l := range lessons {
		label := subjectCode[l.SubjectID]
		for _, gid := range l.GroupIDs {
			label += " / " + groupName[gid]
		}
		sl := scheduler.Lesson{
			ID: l.ID, Label: label, TeacherID: l.TeacherID, GroupIDs: l.GroupIDs, RoomKind: l.RoomKind,
			FixedRoomID: l.FixedRoomID, Sessions: l.SessionsPerWeek, Duration: l.PeriodsPerSession, IsLab: l.IsLab,
		}
		for _, r := range l.Retake {
			sl.RetakeGroupIDs = append(sl.RetakeGroupIDs, r.GroupID)
			sl.RetakeStudents += r.Students
		}
		for _, pin := range l.Pins {
			sl.Pins = append(sl.Pins, scheduler.Pin{Day: pin.Day, Start: pin.Start, RoomID: pin.RoomID})
		}
		p.Lessons = append(p.Lessons, sl)
	}
	return p, nil
}

// EntriesToPlacements converts stored entries back to engine placements
// (used to validate a stored timetable against the rules).
func EntriesToPlacements(es []store.EntryView) []scheduler.Placement {
	out := make([]scheduler.Placement, 0, len(es))
	for _, e := range es {
		out = append(out, scheduler.Placement{LessonID: e.LessonID, Day: e.Day, Start: e.Start, Duration: e.Duration, RoomID: e.RoomID, TeacherID: e.TeacherID})
	}
	return out
}
