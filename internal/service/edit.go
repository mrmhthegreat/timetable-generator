package service

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/mrmhthegreat/timetable-generator/internal/scheduler"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

// ---- requests and results ----

// EditOp is one change to a generated timetable.
//
//	move   {entry_id, day, start, room_id?}   put an existing session somewhere else
//	add    {lesson_id, day, start, room_id?}  place a session the generator could not fit
//	delete {entry_id}                         take a session out
//
// room_id may be left out: the current room is kept if it is still free there,
// otherwise any suitable free room is chosen.
type EditOp struct {
	Op       string `json:"op"`
	EntryID  int64  `json:"entry_id"`
	LessonID int64  `json:"lesson_id"`
	Day      *int   `json:"day"`
	Start    *int   `json:"start"`
	RoomID   int64  `json:"room_id"`
}

// EditRequest is applied all together or not at all. Only the END result is
// checked, so swapping two sessions is just two moves in one request.
type EditRequest struct {
	Edits []EditOp `json:"edits"`
	// Force lets a person in charge bend an institution RULE (e.g. "max 3 periods in a row").
	// It never overrides a physical clash (double booking, a closed room, ...).
	Force bool `json:"force"`
}

type EditResult struct {
	Run      store.Run             `json:"run"`
	Added    []store.Entry         `json:"added,omitempty"`
	Warnings []scheduler.Violation `json:"warnings"` // rules that were knowingly bent
}

// EditRejected: the edit would break something. Nothing was changed.
type EditRejected struct {
	Violations []scheduler.Violation `json:"violations"`
	CanForce   bool                  `json:"can_force"` // true when only institution rules (not clashes) are in the way
}

func (e *EditRejected) Error() string {
	if e.CanForce {
		return "this edit bends an institution rule: review it, then repeat with force=true if you really mean it"
	}
	return "this edit is not possible: it would cause a clash"
}

// LockedError: the run is approved.
type LockedError struct{}

func (LockedError) Error() string {
	return "this run is approved, so it is locked: copy it (POST .../copy) and edit the copy, or revoke the approval first"
}

// FrozenError: the institution is frozen, so nothing may change.
type FrozenError struct{}

func (FrozenError) Error() string {
	return `this institution is frozen: no changes are allowed until an owner unfreezes it (PATCH /institutions/:id {"locked": false})`
}

var editMu sync.Mutex // edits are read-modify-write: do one at a time

// ---- making messages readable ----

var refRe = regexp.MustCompile(`\b(lesson|teacher|group|room) (\d+)\b`)
var slotRe = regexp.MustCompile(`day (\d+) period (\d+)`)

type namer struct {
	lesson, teacher, group, room map[int64]string
	days                         []string
}

func newNamer(p scheduler.Problem, workingDays []int) namer {
	n := namer{map[int64]string{}, map[int64]string{}, map[int64]string{}, map[int64]string{}, nil}
	for _, l := range p.Lessons {
		n.lesson[l.ID] = l.Label
	}
	for _, t := range p.Teachers {
		n.teacher[t.ID] = t.Name
	}
	for _, g := range p.Groups {
		n.group[g.ID] = g.Name
	}
	for _, r := range p.Rooms {
		n.room[r.ID] = r.Name
	}
	names := []string{"", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}
	for _, d := range workingDays {
		n.days = append(n.days, names[d])
	}
	return n
}

// human turns "teacher 4 double-booked at day 1 period 2" into
// `teacher "Ms Khan" double-booked at Tuesday period 3`.
func (n namer) human(msg string) string {
	msg = slotRe.ReplaceAllStringFunc(msg, func(m string) string {
		sub := slotRe.FindStringSubmatch(m)
		d, _ := strconv.Atoi(sub[1])
		per, _ := strconv.Atoi(sub[2])
		day := "day " + sub[1]
		if d >= 0 && d < len(n.days) {
			day = n.days[d]
		}
		return fmt.Sprintf("%s period %d", day, per+1)
	})
	return refRe.ReplaceAllStringFunc(msg, func(m string) string {
		sub := refRe.FindStringSubmatch(m)
		id, _ := strconv.ParseInt(sub[2], 10, 64)
		var name string
		switch sub[1] {
		case "lesson":
			name = n.lesson[id]
		case "teacher":
			name = n.teacher[id]
		case "group":
			name = n.group[id]
		case "room":
			name = n.room[id]
		}
		if name == "" {
			return m
		}
		return fmt.Sprintf("%s %q", sub[1], name)
	})
}

func (n namer) violations(vs []scheduler.Violation) []scheduler.Violation {
	out := make([]scheduler.Violation, len(vs))
	for i, v := range vs {
		out[i] = scheduler.Violation{Kind: v.Kind, Message: n.human(v.Message)}
	}
	return out
}

// Humanize replaces ids in rule/clash messages with names ("group 9" -> group "BSCS 2nd B").
func Humanize(p scheduler.Problem, workingDays []int, msgs []string) []string {
	n := newNamer(p, workingDays)
	out := make([]string, len(msgs))
	for i, m := range msgs {
		out[i] = n.human(m)
	}
	return out
}

// ---- editing ----

type item struct {
	e      store.Entry
	fresh  bool
	moved  bool
	auto   bool // choose the room automatically
	opName string
}

func toPlacements(items []*item) []scheduler.Placement {
	out := make([]scheduler.Placement, len(items))
	for i, it := range items {
		out[i] = scheduler.Placement{LessonID: it.e.LessonID, Day: it.e.Day, Start: it.e.Start, Duration: it.e.Duration, RoomID: it.e.RoomID, TeacherID: it.e.TeacherID}
	}
	return out
}

// editable loads a run and makes sure it may be edited.
func (g *Generator) editable(ctx context.Context, runID int64) (store.Run, error) {
	run, err := g.Store.GetRun(ctx, runID)
	if err != nil {
		return run, err
	}
	if in, err := g.Store.GetInstitution(ctx, run.InstitutionID); err == nil && in.Locked {
		return run, FrozenError{}
	}
	if run.Status != "done" && run.Status != "partial" {
		return run, store.InvalidError{Msg: `only a finished run (status "done" or "partial") can be edited; this one is "` + run.Status + `"`}
	}
	if a, err := g.Store.GetApproval(ctx, run.InstitutionID); err == nil && a.RunID == run.ID {
		return run, LockedError{}
	}
	return run, nil
}

// EditRun applies hand edits to a finished, unapproved run.
func (g *Generator) EditRun(ctx context.Context, runID int64, req EditRequest, actorID int64, actor string) (EditResult, error) {
	editMu.Lock()
	defer editMu.Unlock()
	var res EditResult
	if len(req.Edits) == 0 {
		return res, store.InvalidError{Msg: "no edits given"}
	}
	run, err := g.editable(ctx, runID)
	if err != nil {
		return res, err
	}
	prob, err := g.LoadProblem(ctx, run.InstitutionID)
	if err != nil {
		return res, err
	}
	inst, err := g.Store.GetInstitution(ctx, run.InstitutionID)
	if err != nil {
		return res, err
	}
	names := newNamer(prob, inst.WorkingDays)
	raw, err := g.Store.RawEntries(ctx, runID)
	if err != nil {
		return res, err
	}
	lessons := map[int64]scheduler.Lesson{}
	for _, l := range prob.Lessons {
		lessons[l.ID] = l
	}
	before := make([]scheduler.Placement, len(raw))
	var items []*item
	byID := map[int64]*item{}
	for i, e := range raw {
		before[i] = scheduler.Placement{LessonID: e.LessonID, Day: e.Day, Start: e.Start, Duration: e.Duration, RoomID: e.RoomID, TeacherID: e.TeacherID}
		it := &item{e: e}
		items = append(items, it)
		byID[e.ID] = it
	}
	var deleted []int64

	for n, op := range req.Edits {
		bad := func(f string, a ...any) error {
			return store.InvalidError{Msg: fmt.Sprintf("edit %d (%s): %s", n+1, op.Op, fmt.Sprintf(f, a...))}
		}
		switch op.Op {
		case "move":
			it := byID[op.EntryID]
			if it == nil {
				return res, bad("no session with entry_id %d in this run", op.EntryID)
			}
			if op.Day == nil || op.Start == nil {
				return res, bad("day and start are required")
			}
			it.e.Day, it.e.Start, it.moved = *op.Day, *op.Start, true
			if op.RoomID != 0 {
				it.e.RoomID = op.RoomID
			} else {
				it.auto = true
			}
		case "add":
			l, ok := lessons[op.LessonID]
			if !ok {
				return res, bad("unknown lesson %d", op.LessonID)
			}
			if op.Day == nil || op.Start == nil {
				return res, bad("day and start are required")
			}
			dur := l.Duration
			if dur <= 0 {
				dur = 1
			}
			it := &item{fresh: true, e: store.Entry{LessonID: l.ID, Day: *op.Day, Start: *op.Start, Duration: dur, TeacherID: l.TeacherID, RoomID: op.RoomID}, auto: op.RoomID == 0}
			items = append(items, it)
		case "delete":
			it := byID[op.EntryID]
			if it == nil {
				return res, bad("no session with entry_id %d in this run", op.EntryID)
			}
			for i, x := range items {
				if x == it {
					items = append(items[:i], items[i+1:]...)
					break
				}
			}
			delete(byID, op.EntryID)
			if !it.fresh {
				deleted = append(deleted, it.e.ID)
			}
		default:
			return res, bad(`op must be "move", "add" or "delete"`)
		}
	}

	// rooms left open: keep the current room if it is free, else pick a suitable one
	var noRoom []scheduler.Violation
	for i, it := range items {
		if !it.auto {
			continue
		}
		pls := toPlacements(items)
		if it.e.RoomID == 0 { // a new session has no current room
			pls[i].RoomID = 0
		}
		if room, ok := scheduler.FindRoom(prob, pls, i, it.e.Day, it.e.Start); ok {
			it.e.RoomID = room
		} else {
			noRoom = append(noRoom, scheduler.Violation{Kind: scheduler.KindClash,
				Message: fmt.Sprintf("no suitable free room for lesson %d at day %d period %d", it.e.LessonID, it.e.Day, it.e.Start)})
		}
	}

	after := toPlacements(items)
	viol := append(noRoom, scheduler.Diff(prob, before, after)...)
	var clashes, rules []scheduler.Violation
	for _, v := range viol {
		if v.Kind == scheduler.KindClash {
			clashes = append(clashes, v)
		} else {
			rules = append(rules, v)
		}
	}
	if len(clashes) > 0 {
		return res, &EditRejected{Violations: names.violations(viol)}
	}
	if len(rules) > 0 && !req.Force {
		return res, &EditRejected{Violations: names.violations(rules), CanForce: true}
	}

	total := 0
	for _, l := range prob.Lessons {
		total += max(l.Sessions, 1)
	}
	status := "done"
	if len(scheduler.Missing(prob, after)) > 0 {
		status = "partial"
	}
	ch := store.EntryChanges{Delete: deleted, Placed: len(items), Total: total, Status: status}
	for _, it := range items {
		switch {
		case it.fresh:
			it.e.Source = "manual"
			ch.Add = append(ch.Add, it.e)
		case it.moved:
			it.e.Source = "manual"
			ch.Update = append(ch.Update, it.e)
		}
	}
	added, err := g.Store.ApplyEntryChanges(ctx, runID, ch)
	if err != nil {
		return res, err
	}
	// remember how it was, so this edit can be undone
	if serr := g.Store.SaveSnapshot(ctx, runID, actor, run.Placed, run.Total, run.Status, raw); serr != nil {
		fmt.Println("snapshot:", serr)
	}
	detail, _ := json.Marshal(req)
	if aerr := g.Store.Audit(ctx, run.InstitutionID, actorID, actor, "timetable.edit", fmt.Sprintf("run %d: %s", runID, detail)); aerr != nil {
		fmt.Println("audit:", aerr)
	}
	res.Added, res.Warnings = added, names.violations(rules)
	if res.Warnings == nil {
		res.Warnings = []scheduler.Violation{}
	}
	res.Run, err = g.Store.GetRun(ctx, runID)
	return res, err
}

// CopyRun makes an editable copy of a finished run (the original stays untouched, and stays approved if it was).
func (g *Generator) CopyRun(ctx context.Context, runID int64, actorID int64, actor string) (store.Run, error) {
	run, err := g.Store.GetRun(ctx, runID)
	if err != nil {
		return run, err
	}
	if run.Status != "done" && run.Status != "partial" {
		return run, store.InvalidError{Msg: "only a finished run can be copied"}
	}
	cp, err := g.Store.CopyRun(ctx, runID, json.RawMessage(fmt.Sprintf(`{"copied_from":%d}`, runID)))
	if err == nil {
		g.Store.Audit(ctx, run.InstitutionID, actorID, actor, "run.copy", fmt.Sprintf("run %d -> run %d", runID, cp.ID))
	}
	return cp, err
}

// ---- helping a person decide where things can go ----

type Alt struct {
	Day        int      `json:"day"`
	DayName    string   `json:"day_name"`
	Start      int      `json:"start"`
	RoomID     int64    `json:"room_id"`
	RoomName   string   `json:"room_name"`
	RuleBreaks []string `json:"rule_breaks"`
}

func (g *Generator) altViews(prob scheduler.Problem, inst store.Institution, opts []scheduler.Option) []Alt {
	n := newNamer(prob, inst.WorkingDays)
	out := make([]Alt, 0, len(opts))
	for _, o := range opts {
		a := Alt{Day: o.Day, Start: o.Start, RoomID: o.RoomID, RoomName: n.room[o.RoomID], RuleBreaks: []string{}}
		if o.Day < len(n.days) {
			a.DayName = n.days[o.Day]
		}
		for _, r := range o.RuleBreaks {
			a.RuleBreaks = append(a.RuleBreaks, n.human(r))
		}
		out = append(out, a)
	}
	return out
}

// Alternatives: where could this session move to?
func (g *Generator) Alternatives(ctx context.Context, runID, entryID int64) ([]Alt, error) {
	run, err := g.Store.GetRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	raw, err := g.Store.RawEntries(ctx, runID)
	if err != nil {
		return nil, err
	}
	idx := -1
	pls := make([]scheduler.Placement, len(raw))
	for i, e := range raw {
		pls[i] = scheduler.Placement{LessonID: e.LessonID, Day: e.Day, Start: e.Start, Duration: e.Duration, RoomID: e.RoomID, TeacherID: e.TeacherID}
		if e.ID == entryID {
			idx = i
		}
	}
	if idx < 0 {
		return nil, store.ErrNotFound
	}
	prob, err := g.LoadProblem(ctx, run.InstitutionID)
	if err != nil {
		return nil, err
	}
	inst, err := g.Store.GetInstitution(ctx, run.InstitutionID)
	if err != nil {
		return nil, err
	}
	return g.altViews(prob, inst, scheduler.Alternatives(prob, pls, idx)), nil
}

type MissingSession struct {
	LessonID int64  `json:"lesson_id"`
	Label    string `json:"label"`
	Missing  int    `json:"missing"`
	Duration int    `json:"periods_per_session"`
}

// Unplaced lists lessons that still need sessions placed in this run.
func (g *Generator) Unplaced(ctx context.Context, runID int64) ([]MissingSession, error) {
	run, err := g.Store.GetRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	prob, err := g.LoadProblem(ctx, run.InstitutionID)
	if err != nil {
		return nil, err
	}
	raw, err := g.Store.RawEntries(ctx, runID)
	if err != nil {
		return nil, err
	}
	have := map[int64]int{}
	for _, e := range raw {
		have[e.LessonID]++
	}
	out := []MissingSession{}
	for _, l := range prob.Lessons {
		if m := max(l.Sessions, 1) - have[l.ID]; m > 0 {
			out = append(out, MissingSession{LessonID: l.ID, Label: l.Label, Missing: m, Duration: max(l.Duration, 1)})
		}
	}
	return out, nil
}

// AddOptions: where could one more session of this lesson go?
func (g *Generator) AddOptions(ctx context.Context, runID, lessonID int64) ([]Alt, error) {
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
	raw, err := g.Store.RawEntries(ctx, runID)
	if err != nil {
		return nil, err
	}
	pls := make([]scheduler.Placement, len(raw))
	for i, e := range raw {
		pls[i] = scheduler.Placement{LessonID: e.LessonID, Day: e.Day, Start: e.Start, Duration: e.Duration, RoomID: e.RoomID, TeacherID: e.TeacherID}
	}
	return g.altViews(prob, inst, scheduler.AddOptions(prob, pls, lessonID)), nil
}

var _ = strings.TrimSpace
