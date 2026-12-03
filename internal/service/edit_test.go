package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mrmhthegreat/timetable-generator/internal/scheduler"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

// schoolWithTimetable builds a small school and generates a timetable for it.
func schoolWithTimetable(t *testing.T, rules *scheduler.Rules) (*store.Store, *Generator, store.Institution, store.Run) {
	t.Helper()
	ctx := context.Background()
	st := newStore(t)
	in, err := CreateInstitution(ctx, st, InstitutionSpec{Name: "Edit School", Kind: "school", Rules: rules}, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"R1", "R2", "R3"} {
		st.CreateRoom(ctx, in.ID, store.Room{Name: n})
	}
	tch := map[string]store.Teacher{}
	for _, n := range []string{"Ms Khan", "Mr Ali", "Mrs Raza"} {
		tch[n], _ = st.CreateTeacher(ctx, in.ID, store.Teacher{Name: n})
	}
	grp := map[string]store.Group{}
	for _, n := range []string{"6-A", "6-B"} {
		grp[n], _ = st.CreateGroup(ctx, in.ID, store.Group{Name: n, Strength: 25})
	}
	sub := map[string]store.Subject{}
	for _, n := range []string{"MATH", "ENG", "SCI"} {
		sub[n], _ = st.CreateSubject(ctx, in.ID, store.Subject{Code: n})
	}
	mk := func(s, tn, g string, sessions int) {
		if _, err := st.CreateLesson(ctx, in.ID, store.LessonInput{SubjectID: sub[s].ID, TeacherID: tch[tn].ID, GroupIDs: []int64{grp[g].ID}, SessionsPerWeek: sessions}); err != nil {
			t.Fatal(err)
		}
	}
	mk("MATH", "Ms Khan", "6-A", 3)
	mk("ENG", "Mr Ali", "6-A", 3)
	mk("MATH", "Ms Khan", "6-B", 3)
	mk("SCI", "Mrs Raza", "6-B", 3)
	gen := &Generator{Store: st}
	run, err := gen.GenerateSync(ctx, in.ID, Request{Seed: 3, TimeoutSeconds: 10, Workers: 1})
	if err != nil || run.Status != "done" {
		t.Fatalf("%+v %v", run, err)
	}
	return st, gen, in, run
}

func intp(i int) *int { return &i }

func check(t *testing.T, gen *Generator, in store.Institution, runID int64) []scheduler.Violation {
	t.Helper()
	ctx := context.Background()
	prob, _ := gen.LoadProblem(ctx, in.ID)
	es, _ := gen.Store.ListEntries(ctx, runID, store.EntryFilter{})
	return scheduler.CheckDetailed(prob, EntriesToPlacements(es))
}

func TestEditMoveToAnAlternative(t *testing.T) {
	ctx := context.Background()
	_, gen, in, run := schoolWithTimetable(t, nil)
	raw, _ := gen.Store.RawEntries(ctx, run.ID)
	target := raw[0]
	alts, err := gen.Alternatives(ctx, run.ID, target.ID)
	if err != nil || len(alts) == 0 {
		t.Fatalf("a quiet timetable must have somewhere to move to: %v %v", alts, err)
	}
	if alts[0].DayName == "" || alts[0].RoomName == "" || len(alts[0].RuleBreaks) != 0 {
		t.Fatalf("best option should be clean and named: %+v", alts[0])
	}
	res, err := gen.EditRun(ctx, run.ID, EditRequest{Edits: []EditOp{{Op: "move", EntryID: target.ID, Day: intp(alts[0].Day), Start: intp(alts[0].Start)}}}, 7, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if res.Run.Status != "done" || res.Run.Placed != res.Run.Total || len(res.Warnings) != 0 {
		t.Fatalf("%+v", res)
	}
	es, _ := gen.Store.RawEntries(ctx, run.ID)
	var moved store.Entry
	for _, e := range es {
		if e.ID == target.ID {
			moved = e
		}
	}
	if moved.Day != alts[0].Day || moved.Start != alts[0].Start || moved.Source != "manual" {
		t.Fatalf("%+v", moved)
	}
	if v := check(t, gen, in, run.ID); len(v) != 0 {
		t.Fatalf("an accepted edit must leave a fully valid timetable: %+v", v)
	}
	rows, _ := gen.Store.ListAudit(ctx, in.ID, 5)
	if len(rows) == 0 || rows[0].Action != "timetable.edit" || rows[0].Actor != "tester" || rows[0].UserID != 7 {
		t.Fatalf("the edit must be in the audit trail: %+v", rows)
	}
}

func TestEditClashIsRefusedAndNothingChanges(t *testing.T) {
	ctx := context.Background()
	_, gen, _, run := schoolWithTimetable(t, nil)
	raw, _ := gen.Store.RawEntries(ctx, run.ID)
	// two sessions of the same teacher (Ms Khan teaches 2 lessons): put one on top of the other
	var a, b store.Entry
	found := false
	for i := range raw {
		for j := range raw {
			if i != j && raw[i].TeacherID == raw[j].TeacherID && (raw[i].Day != raw[j].Day || raw[i].Start != raw[j].Start) {
				a, b, found = raw[i], raw[j], true
			}
		}
		if found {
			break
		}
	}
	for _, force := range []bool{false, true} {
		_, err := gen.EditRun(ctx, run.ID, EditRequest{Force: force, Edits: []EditOp{{Op: "move", EntryID: a.ID, Day: intp(b.Day), Start: intp(b.Start)}}}, 0, "t")
		var rej *EditRejected
		if !errors.As(err, &rej) || rej.CanForce {
			t.Fatalf("force=%v: a clash must be refused and never forceable: %v", force, err)
		}
		msg := rej.Violations[0].Message
		if !strings.Contains(msg, `"`) || strings.Contains(msg, "teacher 1") {
			t.Fatalf("the message should use names, not numbers: %q", msg)
		}
	}
	again, _ := gen.Store.RawEntries(ctx, run.ID)
	for i := range raw {
		if again[i] != raw[i] {
			t.Fatal("a refused edit must change nothing")
		}
	}
}

func TestEditRuleCanBeBentOnlyWithForce(t *testing.T) {
	ctx := context.Background()
	// "a lesson at most once a day" makes many free slots rule-bending but clash-free
	_, gen, in, run := schoolWithTimetable(t, &scheduler.Rules{MaxLessonPerDay: 1})
	raw, _ := gen.Store.RawEntries(ctx, run.ID)
	var entry store.Entry
	var opt Alt
	for _, e := range raw {
		alts, _ := gen.Alternatives(ctx, run.ID, e.ID)
		for _, a := range alts {
			if len(a.RuleBreaks) > 0 {
				entry, opt = e, a
				break
			}
		}
		if opt.RuleBreaks != nil {
			break
		}
	}
	if opt.RuleBreaks == nil {
		t.Fatal("expected at least one clash-free but rule-bending option")
	}
	if !strings.Contains(opt.RuleBreaks[0], "sessions on") {
		t.Fatalf("unexpected rule text %q", opt.RuleBreaks[0])
	}
	op := EditOp{Op: "move", EntryID: entry.ID, Day: intp(opt.Day), Start: intp(opt.Start)}
	_, err := gen.EditRun(ctx, run.ID, EditRequest{Edits: []EditOp{op}}, 0, "t")
	var rej *EditRejected
	if !errors.As(err, &rej) || !rej.CanForce {
		t.Fatalf("a rule-bending edit should be refused but forceable: %v", err)
	}
	res, err := gen.EditRun(ctx, run.ID, EditRequest{Force: true, Edits: []EditOp{op}}, 0, "t")
	if err != nil || len(res.Warnings) == 0 || res.Run.Status != "done" {
		t.Fatalf("%+v %v", res, err)
	}
	// the exception is visible: no clashes, but the rule problem is reported
	var clashes, policies int
	for _, v := range check(t, gen, in, run.ID) {
		if v.Kind == scheduler.KindClash {
			clashes++
		} else {
			policies++
		}
	}
	if clashes != 0 || policies == 0 {
		t.Fatalf("clashes=%d policies=%d", clashes, policies)
	}
}

func TestEditDeleteThenAddBack(t *testing.T) {
	ctx := context.Background()
	_, gen, _, run := schoolWithTimetable(t, nil)
	raw, _ := gen.Store.RawEntries(ctx, run.ID)
	victim := raw[len(raw)/2]
	res, err := gen.EditRun(ctx, run.ID, EditRequest{Edits: []EditOp{{Op: "delete", EntryID: victim.ID}}}, 0, "t")
	if err != nil || res.Run.Status != "partial" || res.Run.Placed != len(raw)-1 {
		t.Fatalf("%+v %v", res.Run, err)
	}
	missing, _ := gen.Unplaced(ctx, run.ID)
	if len(missing) != 1 || missing[0].LessonID != victim.LessonID || missing[0].Missing != 1 {
		t.Fatalf("%+v", missing)
	}
	opts, err := gen.AddOptions(ctx, run.ID, victim.LessonID)
	if err != nil || len(opts) == 0 {
		t.Fatalf("%v %v", opts, err)
	}
	res, err = gen.EditRun(ctx, run.ID, EditRequest{Edits: []EditOp{{Op: "add", LessonID: victim.LessonID, Day: intp(opts[0].Day), Start: intp(opts[0].Start)}}}, 0, "t")
	if err != nil || res.Run.Status != "done" || len(res.Added) != 1 || res.Added[0].Source != "manual" {
		t.Fatalf("%+v %v", res, err)
	}
	if missing, _ = gen.Unplaced(ctx, run.ID); len(missing) != 0 {
		t.Fatalf("%+v", missing)
	}
	// adding a session that is not missing is refused
	_, err = gen.EditRun(ctx, run.ID, EditRequest{Edits: []EditOp{{Op: "add", LessonID: victim.LessonID, Day: intp(opts[0].Day), Start: intp(opts[0].Start)}}}, 0, "t")
	var rej *EditRejected
	if !errors.As(err, &rej) {
		t.Fatalf("one session too many must be refused: %v", err)
	}
}

func TestEditApprovedRunIsLockedUntilCopied(t *testing.T) {
	ctx := context.Background()
	st, gen, in, run := schoolWithTimetable(t, nil)
	st.UpsertApproval(ctx, store.Approval{InstitutionID: in.ID, RunID: run.ID, ApprovedBy: "Principal"})
	raw, _ := gen.Store.RawEntries(ctx, run.ID)
	alts, _ := gen.Alternatives(ctx, run.ID, raw[0].ID)
	op := EditOp{Op: "move", EntryID: raw[0].ID, Day: intp(alts[0].Day), Start: intp(alts[0].Start)}

	if _, err := gen.EditRun(ctx, run.ID, EditRequest{Edits: []EditOp{op}}, 0, "t"); !errors.As(err, new(LockedError)) {
		t.Fatalf("an approved run must be locked: %v", err)
	}
	cp, err := gen.CopyRun(ctx, run.ID, 0, "t")
	if err != nil || cp.ID == run.ID {
		t.Fatal(err)
	}
	copyRaw, _ := gen.Store.RawEntries(ctx, cp.ID)
	op.EntryID = copyRaw[0].ID
	if _, err := gen.EditRun(ctx, cp.ID, EditRequest{Edits: []EditOp{op}}, 0, "t"); err != nil {
		t.Fatalf("the copy must be editable: %v", err)
	}
	orig, _ := gen.Store.RawEntries(ctx, run.ID)
	for i := range raw {
		if orig[i] != raw[i] {
			t.Fatal("the approved original must be untouched")
		}
	}
	if a, _ := st.GetApproval(ctx, in.ID); a.RunID != run.ID {
		t.Fatal("approval must still point at the original")
	}
	// a run that is not finished cannot be edited
	q, _ := st.CreateRun(ctx, in.ID, 1, nil)
	if _, err := gen.EditRun(ctx, q.ID, EditRequest{Edits: []EditOp{op}}, 0, "t"); err == nil {
		t.Fatal("a queued run cannot be edited")
	}
}

// Swapping two sessions needs BOTH moves at once: after the first move alone they would clash.
func TestEditSwapInOneRequest(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	in, _ := CreateInstitution(ctx, st, InstitutionSpec{Name: "S", Kind: "school", Rules: &scheduler.Rules{}}, "")
	st.CreateRoom(ctx, in.ID, store.Room{Name: "R1"})
	st.CreateRoom(ctx, in.ID, store.Room{Name: "R2"})
	g, _ := st.CreateGroup(ctx, in.ID, store.Group{Name: "G"})
	var ids []int64
	for _, n := range []string{"T1", "T2"} {
		tch, _ := st.CreateTeacher(ctx, in.ID, store.Teacher{Name: n})
		sub, _ := st.CreateSubject(ctx, in.ID, store.Subject{Code: n})
		l, _ := st.CreateLesson(ctx, in.ID, store.LessonInput{SubjectID: sub.ID, TeacherID: tch.ID, GroupIDs: []int64{g.ID}})
		ids = append(ids, l.ID)
	}
	gen := &Generator{Store: st}
	run, err := gen.GenerateSync(ctx, in.ID, Request{Seed: 1, TimeoutSeconds: 5, Workers: 1})
	if err != nil || run.Status != "done" {
		t.Fatal(err)
	}
	raw, _ := st.RawEntries(ctx, run.ID)
	a, b := raw[0], raw[1]
	_, err = gen.EditRun(ctx, run.ID, EditRequest{Edits: []EditOp{{Op: "move", EntryID: a.ID, Day: intp(b.Day), Start: intp(b.Start)}}}, 0, "t")
	if err == nil {
		t.Fatal("moving only one onto the other must clash")
	}
	if _, err := gen.EditRun(ctx, run.ID, EditRequest{Edits: []EditOp{
		{Op: "move", EntryID: a.ID, Day: intp(b.Day), Start: intp(b.Start)},
		{Op: "move", EntryID: b.ID, Day: intp(a.Day), Start: intp(a.Start)},
	}}, 0, "t"); err != nil {
		t.Fatalf("a swap must work: %v", err)
	}
	after, _ := st.RawEntries(ctx, run.ID)
	for _, e := range after {
		if e.ID == a.ID && (e.Day != b.Day || e.Start != b.Start) || e.ID == b.ID && (e.Day != a.Day || e.Start != a.Start) {
			t.Fatalf("not swapped: %+v", e)
		}
	}
}

func TestEditBadRequests(t *testing.T) {
	ctx := context.Background()
	_, gen, _, run := schoolWithTimetable(t, nil)
	raw, _ := gen.Store.RawEntries(ctx, run.ID)
	for name, req := range map[string]EditRequest{
		"empty":          {},
		"unknown op":     {Edits: []EditOp{{Op: "teleport"}}},
		"unknown entry":  {Edits: []EditOp{{Op: "move", EntryID: 99999, Day: intp(0), Start: intp(0)}}},
		"no day":         {Edits: []EditOp{{Op: "move", EntryID: raw[0].ID}}},
		"unknown lesson": {Edits: []EditOp{{Op: "add", LessonID: 99999, Day: intp(0), Start: intp(0)}}},
		"off the week":   {Edits: []EditOp{{Op: "move", EntryID: raw[0].ID, Day: intp(40), Start: intp(0)}}},
		"onto a break":   {Edits: []EditOp{{Op: "move", EntryID: raw[0].ID, Day: intp(0), Start: intp(4)}}}, // period 5 of the school preset is the break
	} {
		if _, err := gen.EditRun(ctx, run.ID, req, 0, "t"); err == nil {
			t.Fatalf("%s: should have been refused", name)
		}
	}
	again, _ := gen.Store.RawEntries(ctx, run.ID)
	for i := range raw {
		if again[i] != raw[i] {
			t.Fatal("refused edits must change nothing")
		}
	}
}

// A rule message names the class, never "g 9".
func TestRuleMessagesUseNames(t *testing.T) {
	ctx := context.Background()
	_, gen, _, run := schoolWithTimetable(t, &scheduler.Rules{MaxGroupConsecutive: 6})
	raw, _ := gen.Store.RawEntries(ctx, run.ID)
	for _, e := range raw {
		alts, _ := gen.Alternatives(ctx, run.ID, e.ID)
		for _, a := range alts {
			for _, rb := range a.RuleBreaks {
				if strings.Contains(rb, "g ") && !strings.Contains(rb, "group") && !strings.Contains(rb, `"`) {
					t.Fatalf("unfriendly rule message: %q", rb)
				}
			}
		}
	}
}
