package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mrmhthegreat/timetable-generator/internal/scheduler"
	"github.com/mrmhthegreat/timetable-generator/internal/service"
)

// fakeOllama answers /api/chat with `content` and records the last request.
func fakeOllama(t *testing.T, content string, status int) (*Ollama, *map[string]any) {
	t.Helper()
	last := map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/chat":
			json.NewDecoder(r.Body).Decode(&last)
			if status != 200 {
				http.Error(w, "boom", status)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"role": "assistant", "content": content}, "done": true})
		case "/api/tags":
			json.NewEncoder(w).Encode(map[string]any{"models": []map[string]string{{"name": "llama3.1:latest"}, {"name": "qwen2.5:7b"}}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL, "llama3.1"), &last
}

func problem() scheduler.Problem {
	return scheduler.Problem{
		Days: 5, Periods: []scheduler.Period{{}, {}, {Break: true}, {}},
		Rooms:    []scheduler.Room{{ID: 1, Kind: "lecture"}},
		Teachers: []scheduler.Teacher{{ID: 1, Name: "Ms Khan"}},
		Groups:   []scheduler.Group{{ID: 1, Name: "6-A"}},
		Lessons: []scheduler.Lesson{
			{ID: 10, Label: "MATH / 6-A", TeacherID: 1, GroupIDs: []int64{1}, RoomKind: "lecture", Sessions: 3, Duration: 1},
			{ID: 11, Label: "ENG / 6-A", TeacherID: 1, GroupIDs: []int64{1}, RoomKind: "lecture", Sessions: 2, Duration: 1},
		},
	}
}

func TestStatus(t *testing.T) {
	o, _ := fakeOllama(t, "{}", 200)
	st := o.Status(context.Background())
	if !st.Reachable || !st.HasModel || len(st.Models) != 2 {
		t.Fatalf("%+v", st)
	}
	o.Model = "mistral"
	if o.Status(context.Background()).HasModel {
		t.Fatal("mistral is not installed")
	}
	dead := New("http://127.0.0.1:1", "x")
	if st := dead.Status(context.Background()); st.Reachable || st.Error == "" {
		t.Fatalf("%+v", st)
	}
}

func TestHintsAreValidatedAndRequestIsStructured(t *testing.T) {
	// the model returns a mix of good and bad answers (bad lesson id, break period, day out of range, wrapped in prose)
	reply := "Sure! Here you go:\n```json\n" + `{
	  "priority":[{"lesson_id":10,"boost":99},{"lesson_id":777,"boost":5}],
	  "preferred":[{"lesson_id":10,"day":1,"period":0},{"lesson_id":10,"day":1,"period":2},{"lesson_id":10,"day":9,"period":0},{"lesson_id":555,"day":0,"period":0}],
	  "notes":"ok"}` + "\n```"
	o, last := fakeOllama(t, reply, 200)
	h, err := o.Hints(context.Background(), problem())
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Priority) != 1 || h.Priority[10] != 10 { // 777 ignored, 99 clamped to 10
		t.Fatalf("priority: %+v", h.Priority)
	}
	if len(h.Preferred[10]) != 1 || h.Preferred[10][0] != (scheduler.Slot{Day: 1, Period: 0}) || len(h.Preferred) != 1 {
		t.Fatalf("preferred: %+v", h.Preferred)
	}
	// the request really asks for structured JSON, non-streaming, deterministic
	if (*last)["stream"] != false || (*last)["model"] != "llama3.1" || (*last)["format"] == nil {
		t.Fatalf("request: %+v", *last)
	}
	msgs := (*last)["messages"].([]any)
	user := msgs[1].(map[string]any)["content"].(string)
	if !strings.Contains(user, "MATH / 6-A") || !strings.Contains(user, "Breaks at period numbers: 2") {
		t.Fatalf("prompt missing data:\n%s", user)
	}
}

func TestExplain(t *testing.T) {
	o, _ := fakeOllama(t, `{"summary":"Ms Khan has too many classes.","suggestions":["Add a second maths teacher","Free her Friday"]}`, 200)
	sol := scheduler.Solution{Total: 5, Unplaced: []scheduler.Unplaced{{LessonID: 10, Label: "MATH / 6-A", Session: 3, Reason: "not enough free time"}}}
	raw, err := o.Explain(context.Background(), problem(), sol)
	if err != nil {
		t.Fatal(err)
	}
	var a Advice
	json.Unmarshal(raw, &a)
	if !strings.Contains(a.Summary, "Khan") || len(a.Suggestions) != 2 {
		t.Fatalf("%s", raw)
	}
	empty, _ := fakeOllama(t, `{"summary":"","suggestions":[]}`, 200)
	if _, err := empty.Explain(context.Background(), problem(), sol); err == nil {
		t.Fatal("an empty explanation should be an error")
	}
}

func TestMapColumnsRejectsInventedHeaders(t *testing.T) {
	o, _ := fakeOllama(t, `{"mapping":{"code":"Paper","class":"cohort","teacher":"Nonexistent","banana":"Hrs","theory":"Paper"}}`, 200)
	m, err := o.MapColumns(context.Background(), []string{"Paper", "Cohort", "Prof", "Hrs"}, [][]string{{"Q1", "Z 1", "Dr A", "3"}}, service.Fields())
	if err != nil {
		t.Fatal(err)
	}
	// code=Paper kept; class matched case-insensitively to the REAL header "Cohort";
	// teacher (invented header), banana (invented field) and theory (header reused) are dropped
	if len(m) != 2 || m["code"] != "Paper" || m["class"] != "Cohort" {
		t.Fatalf("%+v", m)
	}
}

func TestFailuresAreErrorsNotPanics(t *testing.T) {
	for name, o := range map[string]*Ollama{
		"http 500":    func() *Ollama { o, _ := fakeOllama(t, "", 500); return o }(),
		"not json":    func() *Ollama { o, _ := fakeOllama(t, "I cannot help with that", 200); return o }(),
		"unreachable": New("http://127.0.0.1:1", "x"),
	} {
		if _, err := o.Hints(context.Background(), problem()); err == nil {
			t.Fatalf("%s: expected an error", name)
		}
	}
}

// Whatever the AI says, the solver output must still be valid.
func TestSolverStaysValidWithNonsenseHints(t *testing.T) {
	p := problem()
	p.Lessons = append(p.Lessons, scheduler.Lesson{ID: 12, Label: "SCI", TeacherID: 1, GroupIDs: []int64{1}, RoomKind: "lecture", Sessions: 2, Duration: 1})
	h := scheduler.Hints{
		Priority:  map[int64]float64{10: 1e9, 99: 5},
		Preferred: map[int64][]scheduler.Slot{10: {{Day: 0, Period: 2}, {Day: 99, Period: 99}, {Day: -1, Period: 0}}, 99: {{Day: 0, Period: 0}}},
	}
	sol, err := scheduler.Solve(context.Background(), p, h, scheduler.Options{Seed: 1, Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	if errs := scheduler.Check(p, sol.Placements); len(errs) != 0 {
		t.Fatalf("%v", errs)
	}
}
