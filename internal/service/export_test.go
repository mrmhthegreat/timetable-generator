package service

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

// a school with labs (2-period sessions), a merged class, a retake and an accented name
func exportFixture(t *testing.T) (*store.Store, store.Institution) {
	t.Helper()
	ctx := context.Background()
	st := newStore(t)
	in, _ := CreateInstitution(ctx, st, InstitutionSpec{Name: "Städtische Schule / Nord", Kind: "college", Meta: map[string]string{"HOD": "Dr José Müller"}}, "")
	for _, r := range []store.Room{{Name: "R1"}, {Name: "R2"}, {Name: "Lab 1", Kind: "lab"}} {
		st.CreateRoom(ctx, in.ID, r)
	}
	tch, _ := st.CreateTeacher(ctx, in.ID, store.Teacher{Name: "José Müller"})
	tch2, _ := st.CreateTeacher(ctx, in.ID, store.Teacher{Name: "Ms Khan"})
	a, _ := st.CreateGroup(ctx, in.ID, store.Group{Name: "BSCS 1", Strength: 30})
	b, _ := st.CreateGroup(ctx, in.ID, store.Group{Name: "BSSE 1", Strength: 28})
	c, _ := st.CreateGroup(ctx, in.ID, store.Group{Name: "BBA 1", Strength: 20})
	s1, _ := st.CreateSubject(ctx, in.ID, store.Subject{Code: "CSC112", Name: "Programming Fundamentals"})
	s2, _ := st.CreateSubject(ctx, in.ID, store.Subject{Code: "MTH101", Name: "Calculus & Analytical Geometry"})
	st.CreateLesson(ctx, in.ID, store.LessonInput{SubjectID: s1.ID, TeacherID: tch.ID, GroupIDs: []int64{a.ID}, SessionsPerWeek: 2})
	st.CreateLesson(ctx, in.ID, store.LessonInput{SubjectID: s1.ID, TeacherID: tch.ID, GroupIDs: []int64{a.ID}, RoomKind: "lab", IsLab: true, PeriodsPerSession: 2})
	st.CreateLesson(ctx, in.ID, store.LessonInput{SubjectID: s2.ID, TeacherID: tch2.ID, GroupIDs: []int64{a.ID, b.ID}, SessionsPerWeek: 2, Retake: []store.Retake{{GroupID: c.ID, Students: 5}}})
	run, err := (&Generator{Store: st}).GenerateSync(ctx, in.ID, Request{Seed: 2, TimeoutSeconds: 5, Workers: 1})
	if err != nil || run.Status != "done" {
		t.Fatalf("%+v %v", run, err)
	}
	return st, in
}

func TestExportXLSX(t *testing.T) {
	ctx := context.Background()
	st, in := exportFixture(t)
	var buf bytes.Buffer
	info, err := Export(ctx, st, in.ID, ExportRequest{Format: "xlsx", Scope: "groups"}, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if info.Filename != "st-dtische-schule-nord-groups.xlsx" && !strings.HasSuffix(info.Filename, "-groups.xlsx") {
		t.Fatal(info.Filename)
	}
	f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("the file must open as a real workbook: %v", err)
	}
	defer f.Close()
	sheets := f.GetSheetList()
	// 3 classes + the flat list; names are legal (the "/" in the school name is not in sheet names, titles are class names)
	if len(sheets) != 4 || sheets[0] != "BBA 1" || sheets[3] != "All sessions" {
		t.Fatalf("%v", sheets)
	}
	rows, _ := f.GetRows("BSCS 1")
	text := ""
	for _, r := range rows {
		text += strings.Join(r, "|") + "\n"
	}
	for _, want := range []string{"Städtische Schule / Nord", "HOD: Dr José Müller", "CSC112", "Programming Fundamentals", "José Müller", "Room Lab 1", "MTH101", "08:30"} {
		if !strings.Contains(text, want) {
			t.Fatalf("sheet BSCS 1 is missing %q:\n%s", want, text)
		}
	}
	// the 2-period lab is one merged cell
	merged, _ := f.GetMergeCells("BSCS 1")
	if len(merged) == 0 {
		t.Fatal("a 2-period lab session must be a merged cell")
	}
	flat, _ := f.GetRows("All sessions")
	if len(flat) != 1+2+1+2 { // header + 2 lectures + 1 lab + 2 shared lectures
		t.Fatalf("expected 6 rows, got %d: %v", len(flat), flat)
	}
	if flat[0][0] != "Day" || flat[1][4] == "" {
		t.Fatalf("%v", flat[:2])
	}
	// the retaking class sees the shared lesson on its sheet too
	retake, _ := f.GetRows("BBA 1")
	joined := ""
	for _, r := range retake {
		joined += strings.Join(r, "|")
	}
	if !strings.Contains(joined, "MTH101") {
		t.Fatal("a retake class must see the lesson it attends")
	}

	// one single teacher
	ts, _ := st.ListTeachers(ctx, in.ID)
	buf.Reset()
	if _, err := Export(ctx, st, in.ID, ExportRequest{Format: "xlsx", Scope: "teachers", ID: ts[0].ID}, &buf); err != nil {
		t.Fatal(err)
	}
	g, _ := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	if l := g.GetSheetList(); len(l) != 2 {
		t.Fatalf("a single teacher = their sheet + the flat list: %v", l)
	}
}

func TestExportPDF(t *testing.T) {
	ctx := context.Background()
	st, in := exportFixture(t)
	var buf bytes.Buffer
	info, err := Export(ctx, st, in.ID, ExportRequest{Format: "pdf", Scope: "groups"}, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if info.ContentType != "application/pdf" || !bytes.HasPrefix(buf.Bytes(), []byte("%PDF-")) || buf.Len() < 5000 {
		t.Fatalf("not a PDF: %d bytes", buf.Len())
	}
	if p := os.Getenv("TT_SAVE_PDF"); p != "" { // for looking at it by hand
		os.WriteFile(p, buf.Bytes(), 0o644)
	}
	if _, err := exec.LookPath("pdftotext"); err != nil {
		t.Log("pdftotext not installed: skipping the content check")
		return
	}
	tmp := t.TempDir() + "/t.pdf"
	os.WriteFile(tmp, buf.Bytes(), 0o644)
	out, err := exec.Command("pdftotext", "-layout", tmp, "-").Output()
	if err != nil {
		t.Fatalf("pdftotext could not read the file: %v", err)
	}
	text := string(out)
	if pages := strings.Count(text, "\f"); pages != 3 {
		t.Fatalf("one page per class expected, got %d", pages)
	}
	for _, want := range []string{"BSCS 1", "BSSE 1", "BBA 1", "CSC112", "Programming Fundamentals", "José Müller", "Dr José Müller", "Room Lab 1", "Monday", "Friday", "08:30", "Page 1 of 3"} {
		if !strings.Contains(text, want) {
			t.Fatalf("PDF is missing %q", want)
		}
	}
}

func TestExportErrors(t *testing.T) {
	ctx := context.Background()
	st, in := exportFixture(t)
	var buf bytes.Buffer
	for name, req := range map[string]ExportRequest{
		"bad format":  {Format: "docx"},
		"bad scope":   {Format: "pdf", Scope: "cats"},
		"unknown id":  {Format: "pdf", Scope: "teachers", ID: 99999},
		"unknown run": {Format: "pdf", RunID: 99999},
	} {
		if _, err := Export(ctx, st, in.ID, req, &buf); err == nil {
			t.Fatalf("%s: should fail", name)
		}
	}
	// an institution with no finished timetable yet
	empty, _ := CreateInstitution(ctx, st, InstitutionSpec{Name: "Empty", Kind: "school"}, "")
	if _, err := Export(ctx, st, empty.ID, ExportRequest{Format: "pdf"}, &buf); err == nil {
		t.Fatal("nothing to export yet should be an error")
	}
	// profiles: unknown profile falls back to default instead of failing
	if _, err := Export(ctx, st, in.ID, ExportRequest{Format: "pdf", Profile: "ramadan"}, &buf); err != nil {
		t.Fatal(err)
	}
}
