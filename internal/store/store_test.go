package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"
)

// Tests run on SQLite in memory by default. To run the SAME tests on
// PostgreSQL:  TEST_DATABASE_URL=postgres://... go test ./internal/store
func open(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = "sqlite::memory:"
	}
	s, err := Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	if s.Dialect == "postgres" { // start from a clean slate
		for _, tbl := range []string{"audit_log", "sessions", "users", "approvals", "timetable_entries", "generation_runs", "pins", "lesson_retake_groups", "lesson_groups", "lessons", "unavailable", "subjects", "student_groups", "teachers", "rooms", "period_times", "periods", "institutions"} {
			s.DB.Exec("DELETE FROM " + tbl)
		}
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err) // fails the test with a stack trace
	}
	return v
}

func TestInstitutionLifecycle(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	in := must(s.CreateInstitution(ctx, Institution{Name: "Demo", Kind: "school", Meta: map[string]string{"Principal": "Ms X"}}, ""))
	got := must(s.GetInstitution(ctx, in.ID))
	if got.Name != "Demo" || len(got.WorkingDays) != 5 || got.Meta["Principal"] != "Ms X" || got.ActiveProfile != "default" {
		t.Fatalf("%+v", got)
	}
	got.Rules.LabGap = 2
	got.WorkingDays = []int{1, 2, 3, 4, 5, 6}
	got.ActiveProfile = "ramadan"
	if err := s.UpdateInstitution(ctx, got); err != nil {
		t.Fatal(err)
	}
	again := must(s.GetInstitution(ctx, in.ID))
	if again.Rules.LabGap != 2 || len(again.WorkingDays) != 6 || again.ActiveProfile != "ramadan" {
		t.Fatalf("%+v", again)
	}
	if _, err := s.GetInstitution(ctx, 999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	if _, err := s.CreateInstitution(ctx, Institution{Name: "x", WorkingDays: []int{1, 1}}, ""); err == nil {
		t.Fatal("duplicate working days should be rejected")
	}
}

func TestPeriodsAndProfiles(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	in := must(s.CreateInstitution(ctx, Institution{Name: "P", Kind: "college"}, ""))
	err := s.SetPeriods(ctx, in.ID, []Period{
		{Label: "1", Times: map[string]TimeRange{"default": {"08:00", "09:00"}, "ramadan": {"08:00", "08:40"}}},
		{Label: "Break", IsBreak: true, Times: map[string]TimeRange{"default": {"09:00", "09:20"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ps := must(s.ListPeriods(ctx, in.ID))
	if len(ps) != 2 || !ps[1].IsBreak || ps[0].Times["ramadan"].End != "08:40" {
		t.Fatalf("%+v", ps)
	}
	if names := ProfileNames(ps); len(names) != 2 || names[0] != "default" {
		t.Fatalf("%v", names)
	}
	if err := s.SetPeriods(ctx, in.ID, []Period{{Label: "x", Times: map[string]TimeRange{"ramadan": {"1", "2"}}}}); err == nil {
		t.Fatal("a period without default times should be rejected")
	}
	// replacing is clean
	if err := s.SetPeriods(ctx, in.ID, []Period{{Label: "only", Times: map[string]TimeRange{"default": {"1", "2"}}}}); err != nil {
		t.Fatal(err)
	}
	if ps = must(s.ListPeriods(ctx, in.ID)); len(ps) != 1 {
		t.Fatalf("%+v", ps)
	}
}

func TestResourcesAndTenantIsolation(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	a := must(s.CreateInstitution(ctx, Institution{Name: "A", Kind: "school"}, ""))
	b := must(s.CreateInstitution(ctx, Institution{Name: "B", Kind: "school"}, ""))

	room := must(s.CreateRoom(ctx, a.ID, Room{Name: "R1", Capacity: 30}))
	if room.Kind != "lecture" {
		t.Fatal("room kind should default to lecture")
	}
	if _, err := s.CreateRoom(ctx, a.ID, Room{Name: "R1"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate name: want ErrConflict, got %v", err)
	}
	if _, err := s.CreateRoom(ctx, b.ID, Room{Name: "R1"}); err != nil {
		t.Fatalf("same name in ANOTHER institution must be fine: %v", err)
	}
	teacher := must(s.CreateTeacher(ctx, a.ID, Teacher{Name: "T", MaxPerDay: 4}))
	group := must(s.CreateGroup(ctx, a.ID, Group{Name: "6-A", Strength: 30}))
	subj := must(s.CreateSubject(ctx, a.ID, Subject{Code: "MATH"}))
	if subj.Name != "MATH" {
		t.Fatal("subject name should default to code")
	}
	otherTeacher := must(s.CreateTeacher(ctx, b.ID, Teacher{Name: "Other"}))

	// a lesson in A cannot use B's teacher
	if _, err := s.CreateLesson(ctx, a.ID, LessonInput{SubjectID: subj.ID, TeacherID: otherTeacher.ID, GroupIDs: []int64{group.ID}}); err == nil {
		t.Fatal("cross-tenant teacher must be rejected")
	}
	if err := s.UpdateRoom(ctx, b.ID, Room{ID: room.ID, Name: "hack"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("B must not edit A's room: %v", err)
	}
	if err := s.Delete(ctx, b.ID, "teacher", teacher.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("B must not delete A's teacher: %v", err)
	}
	if err := s.UpdateTeacher(ctx, a.ID, Teacher{ID: teacher.ID, Name: "T2", MaxPerDay: 3, MaxPerWeek: 12}); err != nil {
		t.Fatal(err)
	}
	if ts := must(s.ListTeachers(ctx, a.ID)); len(ts) != 1 || ts[0].Name != "T2" || ts[0].MaxPerWeek != 12 {
		t.Fatalf("%+v", ts)
	}

	// unavailable times, with ownership check
	if err := s.SetUnavailable(ctx, a.ID, "teacher", teacher.ID, [][2]int{{0, 0}, {1, 2}, {0, 0}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetUnavailable(ctx, a.ID, "teacher", otherTeacher.ID, [][2]int{{0, 0}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cannot set availability of another tenant's teacher: %v", err)
	}
	if err := s.SetUnavailable(ctx, a.ID, "banana", 1, nil); err == nil {
		t.Fatal("unknown kind should be rejected")
	}
	if u := must(s.ListUnavailable(ctx, a.ID)); len(u) != 2 {
		t.Fatalf("%+v", u)
	}
	if err := s.Delete(ctx, a.ID, "teacher", teacher.ID); err != nil {
		t.Fatal(err)
	}
	if u := must(s.ListUnavailable(ctx, a.ID)); len(u) != 0 {
		t.Fatalf("deleting a teacher should remove their unavailable times: %+v", u)
	}
}

func TestLessonsRetakePinsAndRuns(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	in := must(s.CreateInstitution(ctx, Institution{Name: "U", Kind: "university"}, ""))
	room := must(s.CreateRoom(ctx, in.ID, Room{Name: "R1"}))
	teacher := must(s.CreateTeacher(ctx, in.ID, Teacher{Name: "T"}))
	subj := must(s.CreateSubject(ctx, in.ID, Subject{Code: "CS1", Name: "Intro"}))
	var gs []Group
	for _, n := range []string{"A", "B", "C", "D", "E", "F"} {
		gs = append(gs, must(s.CreateGroup(ctx, in.ID, Group{Name: n, Strength: 20})))
	}

	l := must(s.CreateLesson(ctx, in.ID, LessonInput{SubjectID: subj.ID, TeacherID: teacher.ID, GroupIDs: []int64{gs[0].ID, gs[1].ID},
		SessionsPerWeek: 2, PeriodsPerSession: 2, FixedRoomID: room.ID, IsLab: true,
		Retake: []Retake{{gs[2].ID, 5}}}))
	if l.RoomKind != "lab" {
		t.Fatalf("a lab lesson defaults to room kind lab, got %q", l.RoomKind)
	}
	if err := s.AddRetake(ctx, in.ID, l.ID, Retake{gs[3].ID, 4}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddRetake(ctx, in.ID, l.ID, Retake{gs[4].ID, 4}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddRetake(ctx, in.ID, l.ID, Retake{gs[5].ID, 4}); err == nil {
		t.Fatal("a 4th retake group must be rejected (max 3)")
	}
	if err := s.AddRetake(ctx, in.ID, l.ID, Retake{gs[0].ID, 1}); err == nil {
		t.Fatal("a main class cannot also be a retake class")
	}
	if err := s.AddRetake(ctx, in.ID, l.ID, Retake{gs[2].ID, 9}); err != nil { // updating an existing one is fine
		t.Fatal(err)
	}
	pin := must(s.AddPin(ctx, in.ID, l.ID, Pin{Day: 1, Start: 2, RoomID: room.ID}))
	_ = must(s.AddPin(ctx, in.ID, l.ID, Pin{Day: 3, Start: 0}))

	ls := must(s.ListLessons(ctx, in.ID))
	if len(ls) != 1 || len(ls[0].GroupIDs) != 2 || len(ls[0].Retake) != 3 || len(ls[0].Pins) != 2 || ls[0].FixedRoomID != room.ID || !ls[0].IsLab {
		b, _ := json.Marshal(ls)
		t.Fatalf("%s", b)
	}
	if ls[0].Pins[1].RoomID != 0 {
		t.Fatal("a pin without room must read back as 0")
	}
	if err := s.RemoveRetake(ctx, in.ID, l.ID, gs[4].ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePin(ctx, in.ID, pin.ID); err != nil {
		t.Fatal(err)
	}

	// run + entries + filters (retake class sees the lesson too)
	run := must(s.CreateRun(ctx, in.ID, 7, nil))
	if run.Status != "queued" {
		t.Fatal(run.Status)
	}
	entries := []Entry{{LessonID: l.ID, Day: 0, Start: 1, Duration: 2, RoomID: room.ID, TeacherID: teacher.ID}}
	if err := s.FinishRun(ctx, run.ID, "done", 1, 2, json.RawMessage(`{"nodes":5}`), "", entries); err != nil {
		t.Fatal(err)
	}
	r := must(s.GetRun(ctx, run.ID))
	if r.Status != "done" || r.Placed != 1 || string(r.Report) != `{"nodes":5}` {
		t.Fatalf("%+v", r)
	}
	all := must(s.ListEntries(ctx, run.ID, EntryFilter{}))
	if len(all) != 1 || all[0].SubjectCode != "CS1" || len(all[0].GroupNames) != 2 || len(all[0].RetakeNames) != 2 || !all[0].IsLab {
		t.Fatalf("%+v", all)
	}
	for _, f := range []struct {
		name string
		f    EntryFilter
		want int
	}{
		{"main class", EntryFilter{GroupID: gs[0].ID}, 1},
		{"retake class", EntryFilter{GroupID: gs[2].ID}, 1},
		{"unrelated class", EntryFilter{GroupID: gs[5].ID}, 0},
		{"teacher", EntryFilter{TeacherID: teacher.ID}, 1},
		{"room", EntryFilter{RoomID: room.ID + 99}, 0},
	} {
		if got := must(s.ListEntries(ctx, run.ID, f.f)); len(got) != f.want {
			t.Fatalf("%s: want %d got %d", f.name, f.want, len(got))
		}
	}

	// approval
	if _, err := s.GetApproval(ctx, in.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("no approval yet")
	}
	if _, err := s.UpsertApproval(ctx, Approval{InstitutionID: in.ID, RunID: run.ID, ApprovedBy: "HOD"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertApproval(ctx, Approval{InstitutionID: in.ID, RunID: run.ID, ApprovedBy: "Dean", EffectiveFrom: "1 Sep"}); err != nil {
		t.Fatal(err)
	}
	if a := must(s.GetApproval(ctx, in.ID)); a.ApprovedBy != "Dean" || a.EffectiveFrom != "1 Sep" {
		t.Fatalf("%+v", a)
	}
	if err := s.DeleteApproval(ctx, in.ID); err != nil {
		t.Fatal(err)
	}

	// deleting a class cascades through its lessons
	if err := s.Delete(ctx, in.ID, "lesson", l.ID); err != nil {
		t.Fatal(err)
	}
	if ls := must(s.ListLessons(ctx, in.ID)); len(ls) != 0 {
		t.Fatal("lesson should be gone")
	}
}

func TestTenantKeys(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	in := must(s.CreateInstitution(ctx, Institution{Name: "K", Kind: "school"}, HashKey("secret")))
	if id := must(s.InstitutionByKeyHash(ctx, HashKey("secret"))); id != in.ID {
		t.Fatal(id)
	}
	if _, err := s.InstitutionByKeyHash(ctx, HashKey("wrong")); !errors.Is(err, ErrNotFound) {
		t.Fatal("wrong key must not match")
	}
	if _, err := s.InstitutionByKeyHash(ctx, ""); !errors.Is(err, ErrNotFound) {
		t.Fatal("empty key must not match")
	}
	if err := s.SetKeyHash(ctx, in.ID, HashKey("new")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InstitutionByKeyHash(ctx, HashKey("secret")); !errors.Is(err, ErrNotFound) {
		t.Fatal("rotated key must stop working")
	}
}

func TestUsersSessionsAndAudit(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	in := must(s.CreateInstitution(ctx, Institution{Name: "U", Kind: "school"}, ""))
	other := must(s.CreateInstitution(ctx, Institution{Name: "V", Kind: "school"}, ""))

	if has := must(s.HasUsers(ctx)); has {
		t.Fatal("no users yet")
	}
	admin := must(s.CreateUser(ctx, User{Username: "  Root ", Role: RoleAdmin}, "hash"))
	if admin.Username != "root" || admin.InstitutionID != 0 {
		t.Fatalf("%+v", admin)
	}
	ed := must(s.CreateUser(ctx, User{Username: "Ali", InstitutionID: in.ID, Role: RoleEditor, DisplayName: "Mr Ali"}, "h2"))
	if _, err := s.CreateUser(ctx, User{Username: "ali", InstitutionID: other.ID, Role: RoleViewer}, "x"); !errors.Is(err, ErrConflict) {
		t.Fatalf("usernames are unique across the installation: %v", err)
	}
	for _, bad := range []User{
		{Username: "ab", InstitutionID: in.ID, Role: RoleViewer},        // too short
		{Username: "carol", InstitutionID: in.ID, Role: RoleAdmin},      // admin cannot belong to an institution
		{Username: "dave", Role: RoleEditor},                            // non-admin needs an institution
		{Username: "erin", InstitutionID: in.ID, Role: "superhero"},     // unknown role
		{Username: "has space", InstitutionID: in.ID, Role: RoleViewer}, // spaces
	} {
		if _, err := s.CreateUser(ctx, bad, "x"); err == nil {
			t.Fatalf("should be rejected: %+v", bad)
		}
	}
	got, hash, err := s.UserByUsername(ctx, "ALI")
	if err != nil || got.ID != ed.ID || hash != "h2" || !got.Active {
		t.Fatalf("%+v %q %v", got, hash, err)
	}
	if us := must(s.ListUsers(ctx, in.ID)); len(us) != 1 {
		t.Fatalf("an institution lists only its own users: %+v", us)
	}
	if us := must(s.ListUsers(ctx, 0)); len(us) != 2 {
		t.Fatal(len(us))
	}

	// sessions
	if _, err := s.CreateSession(ctx, ed.ID, "tok1", time.Hour); err != nil {
		t.Fatal(err)
	}
	if u := must(s.UserBySession(ctx, "tok1")); u.ID != ed.ID {
		t.Fatalf("%+v", u)
	}
	if _, err := s.UserBySession(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatal("unknown token")
	}
	if _, err := s.CreateSession(ctx, ed.ID, "old", -time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UserBySession(ctx, "old"); !errors.Is(err, ErrNotFound) {
		t.Fatal("an expired session must not work")
	}
	// deactivating logs the user out and blocks the session
	off := false
	if err := s.UpdateUser(ctx, other.ID, ed.ID, UserChange{Active: &off}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another institution cannot manage this user: %v", err)
	}
	if err := s.UpdateUser(ctx, in.ID, ed.ID, UserChange{Active: &off}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UserBySession(ctx, "tok1"); !errors.Is(err, ErrNotFound) {
		t.Fatal("deactivated user must lose the session")
	}
	on := true
	pw := "newhash"
	role := RoleOwner
	if err := s.UpdateUser(ctx, in.ID, ed.ID, UserChange{Active: &on, PasswordHash: &pw, Role: &role}); err != nil {
		t.Fatal(err)
	}
	if _, h, _ := s.UserByUsername(ctx, "ali"); h != "newhash" {
		t.Fatal("password not changed")
	}
	bad := RoleAdmin
	if err := s.UpdateUser(ctx, in.ID, ed.ID, UserChange{Role: &bad}); err == nil {
		t.Fatal("promoting an institution user to admin must be rejected")
	}
	if err := s.DeleteUser(ctx, other.ID, ed.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("cannot delete another institution's user")
	}
	if err := s.DeleteUser(ctx, in.ID, ed.ID); err != nil {
		t.Fatal(err)
	}

	// audit
	for i := 0; i < 3; i++ {
		if err := s.Audit(ctx, in.ID, 0, "root", "test", "n"); err != nil {
			t.Fatal(err)
		}
	}
	s.Audit(ctx, other.ID, 0, "root", "elsewhere", "")
	if rows := must(s.ListAudit(ctx, in.ID, 2)); len(rows) != 2 || rows[0].ID < rows[1].ID {
		t.Fatalf("newest first, limited, only this institution: %+v", rows)
	}
}

func TestEditStorage(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	in := must(s.CreateInstitution(ctx, Institution{Name: "E", Kind: "school"}, ""))
	room := must(s.CreateRoom(ctx, in.ID, Room{Name: "R"}))
	tch := must(s.CreateTeacher(ctx, in.ID, Teacher{Name: "T"}))
	sub := must(s.CreateSubject(ctx, in.ID, Subject{Code: "S"}))
	g := must(s.CreateGroup(ctx, in.ID, Group{Name: "G"}))
	l := must(s.CreateLesson(ctx, in.ID, LessonInput{SubjectID: sub.ID, TeacherID: tch.ID, GroupIDs: []int64{g.ID}, SessionsPerWeek: 2}))
	run := must(s.CreateRun(ctx, in.ID, 1, nil))
	if err := s.FinishRun(ctx, run.ID, "partial", 1, 2, nil, "", []Entry{{LessonID: l.ID, Day: 0, Start: 0, Duration: 1, RoomID: room.ID, TeacherID: tch.ID}}); err != nil {
		t.Fatal(err)
	}
	raw := must(s.RawEntries(ctx, run.ID))
	if len(raw) != 1 {
		t.Fatal(len(raw))
	}

	cp := must(s.CopyRun(ctx, run.ID, json.RawMessage(`{"copied_from":1}`)))
	if cp.ID == run.ID || cp.Status != "partial" || cp.Placed != 1 {
		t.Fatalf("%+v", cp)
	}
	if es := must(s.RawEntries(ctx, cp.ID)); len(es) != 1 || es[0].ID == raw[0].ID {
		t.Fatal("the copy needs its own entry rows")
	}

	// edit the copy only
	moved := raw[0]
	moved.Day, moved.Source = 3, "manual"
	moved.ID = must(s.RawEntries(ctx, cp.ID))[0].ID
	added, err := s.ApplyEntryChanges(ctx, cp.ID, EntryChanges{
		Update: []Entry{moved},
		Add:    []Entry{{LessonID: l.ID, Day: 1, Start: 2, Duration: 1, RoomID: room.ID, TeacherID: tch.ID, Source: "manual"}},
		Placed: 2, Total: 2, Status: "done"})
	if err != nil || len(added) != 1 || added[0].ID == 0 {
		t.Fatalf("%+v %v", added, err)
	}
	if r := must(s.GetRun(ctx, cp.ID)); r.Status != "done" || r.Placed != 2 {
		t.Fatalf("%+v", r)
	}
	if es := must(s.RawEntries(ctx, run.ID)); len(es) != 1 || es[0].Day != 0 {
		t.Fatal("editing the copy must not touch the original")
	}
	// an entry of another run cannot be touched through this run, and a failure rolls everything back
	foreign := raw[0] // belongs to `run`, not `cp`
	foreign.Day = 4
	if _, err := s.ApplyEntryChanges(ctx, cp.ID, EntryChanges{Update: []Entry{foreign}, Placed: 9, Total: 9, Status: "done"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	if r := must(s.GetRun(ctx, cp.ID)); r.Placed != 2 {
		t.Fatal("a failed edit must not change the run's totals")
	}
	if _, err := s.ApplyEntryChanges(ctx, cp.ID, EntryChanges{Delete: []int64{raw[0].ID}, Placed: 0, Total: 2, Status: "partial"}); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleting another run's entry must fail")
	}
}

// A database created by the previous version (no schema_migrations table) upgrades in place.
func TestUpgradeFromOlderVersion(t *testing.T) {
	if os.Getenv("TEST_DATABASE_URL") != "" {
		t.Skip("SQLite-only test")
	}
	ctx := context.Background()
	dir := t.TempDir()
	dsn := "sqlite:" + dir + "/old.db"
	s, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	// turn it back into an "old" database: v1 tables only, no migration bookkeeping, no v2 column
	// (and none of what later versions added: shared-teacher key, frozen flag, reset links, undo history)
	for _, q := range []string{`DROP TABLE schema_migrations`, `DROP TABLE users`, `DROP TABLE sessions`, `DROP TABLE audit_log`,
		`DROP TABLE password_resets`, `DROP TABLE run_snapshots`, `DROP INDEX idx_teachers_person`,
		`ALTER TABLE teachers DROP COLUMN person_key`, `ALTER TABLE institutions DROP COLUMN locked`,
		`ALTER TABLE institutions DROP COLUMN public_pages`} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := s.DB.Exec(`INSERT INTO institutions (name, kind, created_at) VALUES ('Old School', 'school', 'x')`); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = Open(ctx, dsn)
	if err != nil {
		t.Fatalf("upgrade failed: %v", err)
	}
	defer s.Close()
	in := must(s.GetInstitution(ctx, 1))
	if in.Name != "Old School" || !in.PublicPages {
		t.Fatalf("old data must survive and default to public: %+v", in)
	}
	if _, err := s.CreateUser(ctx, User{Username: "newuser", Role: RoleAdmin}, "h"); err != nil {
		t.Fatalf("new tables should exist after the upgrade: %v", err)
	}
	var n int
	s.DB.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n)
	if n != len(migrations) {
		t.Fatalf("every migration should be recorded (%d), got %d", len(migrations), n)
	}
}
