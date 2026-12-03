package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mrmhthegreat/timetable-generator/internal/scheduler"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

func wipe(st *store.Store) {
	if st.Dialect != "postgres" {
		return
	}
	for _, tbl := range []string{"audit_log", "sessions", "users", "approvals", "timetable_entries", "generation_runs", "pins", "lesson_retake_groups", "lesson_groups", "lessons", "unavailable", "subjects", "student_groups", "teachers", "rooms", "period_times", "periods", "institutions"} {
		st.DB.Exec("DELETE FROM " + tbl)
	}
}

func testDSN() string {
	if v := os.Getenv("TEST_DATABASE_URL"); v != "" {
		return v
	}
	return "sqlite::memory:"
}

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), testDSN())
	if err != nil {
		t.Fatal(err)
	}
	wipe(st)
	t.Cleanup(func() { st.Close() })
	return st
}

func uni(t *testing.T, st *store.Store) store.Institution {
	t.Helper()
	in, err := CreateInstitution(context.Background(), st, InstitutionSpec{Name: "CS", Kind: "university"}, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []store.Room{{Name: "R1"}, {Name: "R2"}, {Name: "R3"}, {Name: "Lab1", Kind: "lab"}} {
		if _, err := st.CreateRoom(context.Background(), in.ID, r); err != nil {
			t.Fatal(err)
		}
	}
	return in
}

// the exact layout of the original project's template
const templateCSV = `Sr. No,Course Codes,Name,Class,Theory Cr Hr,Lab Cr Hr,Teacher Name,Department Name
1,CSC112,Programming Fundamentals,BSCS 1,3,1,Mr. Fahad Ali Khan,CS DEPARTMENT
2,MTH101,Calculus,BSCS 1,3,0,Ms. Sana Iqbal,CS DEPARTMENT
3,ENG101,English,BSCS 1,2,0,Ms. Ayesha Noor,CS DEPARTMENT
4,CSC112,Programming Fundamentals,BSSE 1,3,1,Mr. Fahad Ali Khan,CS DEPARTMENT
5,PHY101,Physics,BSCS 1,3,0,Dr. Zara Malik,PHYSICS DEPARTMENT
`

func TestPresetsCreateWorkingInstitutions(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	for _, kind := range []string{"school", "college", "university", "custom"} {
		in, err := CreateInstitution(ctx, st, InstitutionSpec{Name: kind + " x", Kind: kind}, "")
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		ps, _ := st.ListPeriods(ctx, in.ID)
		if len(ps) < 5 {
			t.Fatalf("%s: preset periods missing", kind)
		}
	}
	// explicit values override the preset; unknown presets are rejected
	in, _ := CreateInstitution(ctx, st, InstitutionSpec{Name: "x", Kind: "school", Rules: &scheduler.Rules{}, WorkingDays: []int{1, 2, 3, 4, 5, 6}}, "")
	if in.Rules.MaxLessonPerDay != 0 || len(in.WorkingDays) != 6 {
		t.Fatalf("%+v", in)
	}
	if _, err := CreateInstitution(ctx, st, InstitutionSpec{Name: "x", Preset: "moon"}, ""); err == nil {
		t.Fatal("unknown preset must fail")
	}
	// a made-up kind is fine: dynamic, no preset, no periods yet
	odd, err := CreateInstitution(ctx, st, InstitutionSpec{Name: "Madrasa", Kind: "madrasa"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if ps, _ := st.ListPeriods(ctx, odd.ID); len(ps) != 0 {
		t.Fatal("no preset, so no periods")
	}
}

func TestCSVImportTemplateAndCreditRules(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	in := uni(t, st)

	res, err := ImportCSV(ctx, st, in.ID, strings.NewReader(templateCSV), ImportOptions{Department: "CS DEPARTMENT"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Rows != 4 || res.SkippedOtherDep != 1 || res.LessonsCreated != 6 {
		t.Fatalf("%+v", res)
	}
	if res.Columns["teacher"] != "Teacher Name" || res.Columns["code"] != "Course Codes" || res.Columns["name"] != "Name" {
		t.Fatalf("columns: %+v", res.Columns)
	}
	lessons, _ := st.ListLessons(ctx, in.ID)
	subj, _ := st.ListSubjects(ctx, in.ID)
	code := map[int64]string{}
	for _, s := range subj {
		code[s.ID] = s.Code
	}
	for _, l := range lessons {
		switch {
		case code[l.SubjectID] == "CSC112" && !l.IsLab: // 3 credits @ 90 min = 2 sessions x 1 period
			if l.SessionsPerWeek != 2 || l.PeriodsPerSession != 1 {
				t.Fatalf("CSC112 theory: %+v", l)
			}
		case l.IsLab: // 1 lab credit = one 3-hour session = 2 periods, in a lab room
			if l.SessionsPerWeek != 1 || l.PeriodsPerSession != 2 || l.RoomKind != "lab" {
				t.Fatalf("lab: %+v", l)
			}
		case code[l.SubjectID] == "ENG101": // 2 credits = 2 x 60 min
			if l.SessionsPerWeek != 2 || l.PeriodsPerSession != 1 {
				t.Fatalf("ENG101: %+v", l)
			}
		}
	}

	// importing again creates nothing new
	again, err := ImportCSV(ctx, st, in.ID, strings.NewReader(templateCSV), ImportOptions{Department: "CS DEPARTMENT"})
	if err != nil || again.LessonsCreated != 0 || again.LessonsExisting != 6 {
		t.Fatalf("%+v %v", again, err)
	}
}

func TestCSVDryRunAndAllOrNothing(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	in := uni(t, st)
	res, err := ImportCSV(ctx, st, in.ID, strings.NewReader(templateCSV), ImportOptions{DryRun: true})
	if err != nil || res.LessonsCreated == 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if ls, _ := st.ListLessons(ctx, in.ID); len(ls) != 0 {
		t.Fatal("a dry run must save nothing")
	}
	if ts, _ := st.ListTeachers(ctx, in.ID); len(ts) != 0 {
		t.Fatal("a dry run must not even create teachers")
	}

	bad := "Course Codes,Class,Teacher Name,Theory Cr Hr\nA1,X 1,T1,3\nA2,X 1,T2,abc\n,X 1,T3,3\n"
	_, err = ImportCSV(ctx, st, in.ID, strings.NewReader(bad), ImportOptions{})
	var ie *ImportError
	if !errors.As(err, &ie) || len(ie.Result.Errors) != 2 {
		t.Fatalf("want 2 row errors, got %v", err)
	}
	if ts, _ := st.ListTeachers(ctx, in.ID); len(ts) != 0 {
		t.Fatal("rows before the bad ones must be rolled back")
	}
}

func TestCSVDynamicFormats(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	school, _ := CreateInstitution(ctx, st, InstitutionSpec{Name: "School", Kind: "school"}, "")
	for _, r := range []string{"Room 1", "Room 2"} {
		st.CreateRoom(ctx, school.ID, store.Room{Name: r})
	}
	// semicolons, different header names, "periods per week" instead of credit hours
	csv := "Subject Code;Subject;Section;Instructor;Periods Per Week;Students\nMATH;Mathematics;6-A;Ms Khan;5;32\nENG;English;6-A;Mr Ali;4;32\n"
	res, err := ImportCSV(ctx, st, school.ID, strings.NewReader(csv), ImportOptions{PeriodMinutes: 40})
	if err != nil {
		t.Fatal(err)
	}
	if res.LessonsCreated != 2 || res.Columns["sessions"] != "Periods Per Week" || res.Columns["class"] != "Section" {
		t.Fatalf("%+v", res)
	}
	ls, _ := st.ListLessons(ctx, school.ID)
	if ls[0].SessionsPerWeek != 5 || ls[0].PeriodsPerSession != 1 {
		t.Fatalf("%+v", ls[0])
	}
	gs, _ := st.ListGroups(ctx, school.ID)
	if gs[0].Strength != 32 {
		t.Fatalf("%+v", gs)
	}

	// unfamiliar header names can be mapped explicitly
	weird := "Paper,Cohort,Prof,Hrs\nQ1,Z 1,Dr A,3\n"
	_, err = ImportCSV(ctx, st, school.ID, strings.NewReader(weird), ImportOptions{})
	var mc *MissingColumnsError
	if !errors.As(err, &mc) {
		t.Fatalf("want MissingColumnsError, got %v", err)
	}
	res, err = ImportCSV(ctx, st, school.ID, strings.NewReader(weird), ImportOptions{
		Mapping: map[string]string{"code": "Paper", "class": "Cohort", "teacher": "Prof", "theory": "Hrs"}})
	if err != nil || res.LessonsCreated != 1 {
		t.Fatalf("%+v %v", res, err)
	}
}

type fakeMapper struct{ calls int }

func (f *fakeMapper) MapColumns(ctx context.Context, headers []string, sample [][]string, fields []FieldInfo) (map[string]string, error) {
	f.calls++
	return map[string]string{"code": "Paper", "class": "Cohort", "teacher": "Prof", "theory": "Hrs"}, nil
}

func TestCSVAIMapperOnlyWhenNeeded(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	in := uni(t, st)
	m := &fakeMapper{}
	if _, err := ImportCSV(ctx, st, in.ID, strings.NewReader(templateCSV), ImportOptions{Mapper: m}); err != nil {
		t.Fatal(err)
	}
	if m.calls != 0 {
		t.Fatal("the AI must not be asked when the columns are recognised")
	}
	weird := "Paper,Cohort,Prof,Hrs\nQ1,Z 1,Dr A,3\n"
	res, err := ImportCSV(ctx, st, in.ID, strings.NewReader(weird), ImportOptions{Mapper: m})
	if err != nil || res.LessonsCreated != 1 || m.calls != 1 {
		t.Fatalf("%+v %v calls=%d", res, err, m.calls)
	}
}

func TestMergedCourse(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	in := uni(t, st)
	csv := "Course Code,Class,Teacher,Theory Cr Hr,Merge\nISL1,BSCS 1,Dr A,2,yes\nISL1,BSSE 1,Dr A,2,yes\nISL1,BBA 1,Dr A,2,yes\n"
	res, err := ImportCSV(ctx, st, in.ID, strings.NewReader(csv), ImportOptions{})
	if err != nil || res.LessonsCreated != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if ls, _ := st.ListLessons(ctx, in.ID); len(ls[0].GroupIDs) != 3 {
		t.Fatalf("merged course should be ONE lesson with 3 classes: %+v", ls)
	}
}

// The whole pipeline: preset -> CSV -> precheck -> generate -> check.
func TestEndToEndGeneration(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	in := uni(t, st)
	st.CreateRoom(ctx, in.ID, store.Room{Name: "Lab2", Kind: "lab"})
	if _, err := ImportCSV(ctx, st, in.ID, strings.NewReader(templateCSV), ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	teachers, _ := st.ListTeachers(ctx, in.ID)
	if err := st.SetUnavailable(ctx, in.ID, "teacher", teachers[0].ID, [][2]int{{4, 0}, {4, 1}}); err != nil { // off on Friday morning
		t.Fatal(err)
	}
	gen := &Generator{Store: st}
	run, err := gen.GenerateSync(ctx, in.ID, Request{Seed: 7, TimeoutSeconds: 10})
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != "done" || run.Placed != run.Total || run.Total == 0 {
		t.Fatalf("%+v", run)
	}
	entries, _ := st.ListEntries(ctx, run.ID, store.EntryFilter{})
	prob, _ := gen.LoadProblem(ctx, in.ID)
	if errs := scheduler.Check(prob, EntriesToPlacements(entries)); len(errs) != 0 {
		t.Fatalf("stored timetable breaks rules: %v", errs)
	}
	if m := scheduler.Missing(prob, EntriesToPlacements(entries)); len(m) != 0 {
		t.Fatal(m)
	}
	// the unavailable teacher is really off on Friday morning
	for _, e := range entries {
		if e.TeacherID == teachers[0].ID && e.Day == 4 && e.Start < 2 {
			t.Fatalf("teacher scheduled while unavailable: %+v", e)
		}
	}
}

func TestPrecheckStopsImpossibleRuns(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	in := uni(t, st)
	// 1 lab room, but the CSV asks for far more lab periods than the week has
	var b strings.Builder
	b.WriteString("Course Code,Class,Teacher,Lab Cr Hr\n")
	for i := 0; i < 15; i++ {
		b.WriteString("L" + string(rune('A'+i)) + ",C" + string(rune('A'+i)) + ",T" + string(rune('A'+i)) + ",1\n")
	}
	if _, err := ImportCSV(ctx, st, in.ID, strings.NewReader(b.String()), ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	gen := &Generator{Store: st}
	_, err := gen.GenerateSync(ctx, in.ID, Request{TimeoutSeconds: 2})
	var pe *PrecheckError
	if !errors.As(err, &pe) {
		t.Fatalf("want PrecheckError, got %v", err)
	}
	found := false
	for _, is := range pe.Issues {
		if strings.Contains(is.Message, `"lab"`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("issue should name the lab rooms: %+v", pe.Issues)
	}
	// force overrides, and the result is a partial timetable with reasons
	run, err := gen.GenerateSync(ctx, in.ID, Request{TimeoutSeconds: 2, Force: true})
	if err != nil || run.Status != "partial" {
		t.Fatalf("%+v %v", run, err)
	}
	if !strings.Contains(string(run.Report), `"summary"`) {
		t.Fatalf("report should explain what did not fit: %s", run.Report)
	}
}

func TestStartRunsInBackground(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	in := uni(t, st)
	ImportCSV(ctx, st, in.ID, strings.NewReader(templateCSV), ImportOptions{})
	gen := &Generator{Store: st}
	run, err := gen.Start(ctx, in.ID, Request{Seed: 1, TimeoutSeconds: 5})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		r, _ := st.GetRun(ctx, run.ID)
		if r.Status == "done" || r.Status == "partial" || r.Status == "failed" {
			if r.Status != "done" {
				t.Fatalf("%+v", r)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("run never finished")
}
