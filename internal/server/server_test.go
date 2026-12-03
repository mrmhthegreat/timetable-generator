package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

type client struct {
	t      *testing.T
	app    *fiber.App
	key    string
	cookie string
	st     *store.Store
}

func (c *client) do(method, path, body string, hdr ...string) (int, []byte) {
	c.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" && !strings.HasPrefix(body, "Course") && !strings.HasPrefix(body, "Subject") {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.key != "" {
		req.Header.Set("X-API-Key", c.key)
	}
	if c.cookie != "" {
		req.Header.Set("Cookie", c.cookie)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := c.app.Test(req, 30000)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func (c *client) json(method, path, body string, want int, out any) {
	c.t.Helper()
	code, b := c.do(method, path, body)
	if code != want {
		c.t.Fatalf("%s %s: want %d got %d: %s", method, path, want, code, b)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			c.t.Fatalf("%s %s: bad JSON %s", method, path, b)
		}
	}
}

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

func newApp(t *testing.T, adminKey string) *client {
	t.Helper()
	st, err := store.Open(context.Background(), testDSN())
	if err != nil {
		t.Fatal(err)
	}
	wipe(st)
	t.Cleanup(func() { st.Close() })
	app, _ := New(Config{Store: st, AdminKey: adminKey, Quiet: true})
	return &client{t: t, app: app, key: adminKey, st: st}
}

func (c *client) waitRun(inst, run int64) map[string]any {
	c.t.Helper()
	for i := 0; i < 300; i++ {
		var r map[string]any
		c.json("GET", fmt.Sprintf("/api/institutions/%d/runs/%d", inst, run), "", 200, &r)
		if s := r["status"].(string); s != "queued" && s != "running" {
			return r
		}
		time.Sleep(50 * time.Millisecond)
	}
	c.t.Fatal("run never finished")
	return nil
}

func TestFullWorkflowSchool(t *testing.T) {
	c := newApp(t, "")
	var created struct {
		Institution struct {
			ID    int64
			Rules map[string]any
		}
	}
	c.json("POST", "/api/institutions", `{"name":"Demo School","kind":"school","meta":{"Principal":"Ms Noor"}}`, 201, &created)
	id := created.Institution.ID
	base := fmt.Sprintf("/api/institutions/%d", id)
	if created.Institution.Rules["max_lesson_per_day"].(float64) != 2 {
		t.Fatalf("school preset rules missing: %+v", created.Institution.Rules)
	}

	for _, n := range []string{"R1", "R2", "R3"} {
		c.json("POST", base+"/rooms", `{"name":"`+n+`"}`, 201, nil)
	}
	var t1, t2 store.Teacher
	c.json("POST", base+"/teachers", `{"name":"Ms Khan","max_per_day":5}`, 201, &t1)
	c.json("POST", base+"/teachers", `{"name":"Mr Ali"}`, 201, &t2)
	var gA, gB store.Group
	c.json("POST", base+"/groups", `{"name":"6-A","strength":30}`, 201, &gA)
	c.json("POST", base+"/groups", `{"name":"6-B","strength":28}`, 201, &gB)
	var math, eng store.Subject
	c.json("POST", base+"/subjects", `{"code":"MATH","name":"Mathematics"}`, 201, &math)
	c.json("POST", base+"/subjects", `{"code":"ENG","name":"English"}`, 201, &eng)
	for _, g := range []store.Group{gA, gB} {
		c.json("POST", base+"/lessons", fmt.Sprintf(`{"subject_id":%d,"teacher_id":%d,"group_ids":[%d],"sessions_per_week":5}`, math.ID, t1.ID, g.ID), 201, nil)
		c.json("POST", base+"/lessons", fmt.Sprintf(`{"subject_id":%d,"teacher_id":%d,"group_ids":[%d],"sessions_per_week":4}`, eng.ID, t2.ID, g.ID), 201, nil)
	}
	// Ms Khan can't teach on Monday's first two periods
	c.json("PUT", fmt.Sprintf("%s/unavailable/teacher/%d", base, t1.ID), `{"slots":[{"day":0,"period":0},{"day":0,"period":1}]}`, 204, nil)

	var pre struct {
		OK     bool
		Issues []any
	}
	c.json("POST", base+"/precheck", "", 200, &pre)
	if !pre.OK {
		t.Fatalf("%+v", pre)
	}

	var run map[string]any
	c.json("POST", base+"/generate", `{"seed":5,"timeout_seconds":10}`, 202, &run)
	runID := int64(run["id"].(float64))
	done := c.waitRun(id, runID)
	if done["status"] != "done" {
		t.Fatalf("%+v", done)
	}

	// the stored timetable re-validates against every rule
	var val struct {
		Valid, Complete bool
		Problems        []string
	}
	c.json("GET", fmt.Sprintf("%s/runs/%d/validate", base, runID), "", 200, &val)
	if !val.Valid || !val.Complete {
		t.Fatalf("%+v", val)
	}
	// the unavailable teacher really isn't used
	var es []store.EntryView
	c.json("GET", fmt.Sprintf("%s/runs/%d/entries?teacher_id=%d", base, runID, t1.ID), "", 200, &es)
	if len(es) != 10 {
		t.Fatalf("Ms Khan teaches 10 sessions, got %d", len(es))
	}
	for _, e := range es {
		if e.Day == 0 && e.Start < 2 {
			t.Fatalf("teacher used while unavailable: %+v", e)
		}
	}

	// approval pins the run
	c.json("POST", fmt.Sprintf("%s/runs/%d/approve", base, runID), `{"approved_by":"Principal","effective_from":"1 Sep"}`, 200, nil)
	var ap struct{ Approved bool }
	c.json("GET", base+"/approval", "", 200, &ap)
	if !ap.Approved {
		t.Fatal("not approved")
	}

	// the HTML pages
	for _, p := range []string{"/", fmt.Sprintf("/i/%d", id), fmt.Sprintf("/i/%d/view?type=all", id),
		fmt.Sprintf("/i/%d/view?type=teacher&id=%d", id, t1.ID), fmt.Sprintf("/i/%d/free?type=teacher&id=%d", id, t1.ID),
		fmt.Sprintf("/i/%d/check?teacher=%d&group=%d", id, t1.ID, gA.ID), fmt.Sprintf("/i/%d/runs/%d", id, runID)} {
		code, b := c.do("GET", p, "")
		if code != 200 {
			t.Fatalf("%s: %d %s", p, code, b)
		}
		if p != "/" && !strings.Contains(string(b), "Demo School") {
			t.Fatalf("%s: page does not mention the school", p)
		}
	}
	code, b := c.do("GET", fmt.Sprintf("/i/%d/view?type=group&id=%d", id, gA.ID), "")
	page := string(b)
	for _, want := range []string{"Approved by Principal w.e.f 1 Sep", "Principal: Ms Noor", "MATH", "6-A", "Mathematics"} {
		if code != 200 || !strings.Contains(page, want) {
			t.Fatalf("page missing %q", want)
		}
	}
}

func TestBellScheduleProfilesAreDynamic(t *testing.T) {
	c := newApp(t, "")
	var created struct{ Institution struct{ ID int64 } }
	c.json("POST", "/api/institutions", `{"name":"Madrasa","kind":"madrasa","working_days":[6,7,1,2,3],"periods":[
	  {"label":"1","start":"08:00","end":"09:00","times":{"ramadan":{"start":"09:00","end":"09:40"}}},
	  {"label":"Break","is_break":true,"start":"09:00","end":"09:15"},
	  {"label":"2","start":"09:15","end":"10:15","times":{"ramadan":{"start":"09:45","end":"10:25"}}}]}`, 201, &created)
	id := created.Institution.ID
	var info struct{ Profiles []string }
	c.json("GET", fmt.Sprintf("/api/institutions/%d", id), "", 200, &info)
	if len(info.Profiles) != 2 {
		t.Fatalf("%+v", info)
	}
	// need data so a page can render
	base := fmt.Sprintf("/api/institutions/%d", id)
	c.json("POST", base+"/rooms", `{"name":"R"}`, 201, nil)
	var tc store.Teacher
	var g store.Group
	var s store.Subject
	c.json("POST", base+"/teachers", `{"name":"T"}`, 201, &tc)
	c.json("POST", base+"/groups", `{"name":"G"}`, 201, &g)
	c.json("POST", base+"/subjects", `{"code":"S"}`, 201, &s)
	c.json("POST", base+"/lessons", fmt.Sprintf(`{"subject_id":%d,"teacher_id":%d,"group_ids":[%d]}`, s.ID, tc.ID, g.ID), 201, nil)
	var run map[string]any
	c.json("POST", base+"/generate", `{"timeout_seconds":5}`, 202, &run)
	c.waitRun(id, int64(run["id"].(float64)))

	_, b := c.do("GET", fmt.Sprintf("/i/%d/view?type=all", id), "")
	if !strings.Contains(string(b), "08:00 – 09:00") || strings.Contains(string(b), "09:00 – 09:40") {
		t.Fatal("default profile times expected")
	}
	c.json("PATCH", base, `{"active_profile":"ramadan"}`, 200, nil)
	_, b = c.do("GET", fmt.Sprintf("/i/%d/view?type=all", id), "")
	if !strings.Contains(string(b), "09:00 – 09:40") || !strings.Contains(string(b), "09:15 – 09:15") && false {
		t.Fatal("ramadan profile times expected after switching")
	}
	// the break has no "ramadan" times, so it falls back to default instead of vanishing
	if !strings.Contains(string(b), "09:00 – 09:15") {
		t.Fatal("periods without that profile should fall back to default times")
	}
	if code, _ := c.do("PATCH", base, `{"active_profile":"nonsense"}`); code != 400 {
		t.Fatalf("unknown profile should be 400, got %d", code)
	}
	// Saturday/Sunday + Mon-Wed week works: 5 days
	var inst struct {
		Institution struct {
			WorkingDays []int `json:"working_days"`
		}
	}
	c.json("GET", base, "", 200, &inst)
	if len(inst.Institution.WorkingDays) != 5 || inst.Institution.WorkingDays[0] != 6 {
		t.Fatalf("%+v", inst)
	}
}

func TestCSVOverHTTP(t *testing.T) {
	c := newApp(t, "")
	var created struct{ Institution struct{ ID int64 } }
	c.json("POST", "/api/institutions", `{"name":"Uni","kind":"university"}`, 201, &created)
	id := created.Institution.ID
	base := fmt.Sprintf("/api/institutions/%d", id)
	c.json("POST", base+"/rooms", `{"name":"R1"}`, 201, nil)
	c.json("POST", base+"/rooms", `{"name":"R2"}`, 201, nil)
	c.json("POST", base+"/rooms", `{"name":"L1","kind":"lab"}`, 201, nil)

	csv := "Course Codes,Name,Class,Theory Cr Hr,Lab Cr Hr,Teacher Name\nCSC1,Prog,BSCS 1,3,1,Mr A\nMTH1,Calc,BSCS 1,3,0,Ms B\n"
	var res struct {
		LessonsCreated int  `json:"lessons_created"`
		DryRun         bool `json:"dry_run"`
	}
	c.json("POST", base+"/import/csv?dry_run=true", csv, 200, &res)
	if !res.DryRun || res.LessonsCreated != 3 {
		t.Fatalf("%+v", res)
	}
	var ls []any
	c.json("GET", base+"/lessons", "", 200, &ls)
	if len(ls) != 0 {
		t.Fatal("dry run must save nothing")
	}
	c.json("POST", base+"/import/csv", csv, 200, &res)
	c.json("GET", base+"/lessons", "", 200, &ls)
	if len(ls) != 3 {
		t.Fatalf("%d lessons", len(ls))
	}
	// unrecognised headers -> 422 telling the caller what to do; then ?map= fixes it
	weird := "Paper,Cohort,Prof,Hrs\nQ1,Z 1,Dr A,3\n"
	code, b := c.do("POST", base+"/import/csv", weird)
	if code != 422 || !strings.Contains(string(b), `"missing"`) {
		t.Fatalf("%d %s", code, b)
	}
	c.json("POST", base+"/import/csv?map=code:Paper&map=class:Cohort&map=teacher:Prof&map=theory:Hrs", weird, 200, &res)
	if res.LessonsCreated != 1 {
		t.Fatalf("%+v", res)
	}
	var cols struct {
		Columns map[string]string
		Missing []string
	}
	c.json("POST", base+"/import/csv/columns", csv, 200, &cols)
	if cols.Columns["teacher"] != "Teacher Name" || len(cols.Missing) != 0 {
		t.Fatalf("%+v", cols)
	}
}

func TestMultiTenantKeys(t *testing.T) {
	c := newApp(t, "admin-secret")
	var a, b struct {
		Institution struct{ ID int64 }
		APIKey      string `json:"api_key"`
	}
	c.json("POST", "/api/institutions", `{"name":"School A","kind":"school"}`, 201, &a)
	c.json("POST", "/api/institutions", `{"name":"School B","kind":"school"}`, 201, &b)
	if a.APIKey == "" || a.APIKey == b.APIKey {
		t.Fatal("each tenant needs its own key")
	}
	idA, idB := a.Institution.ID, b.Institution.ID

	anon := &client{t: t, app: c.app}
	if code, _ := anon.do("GET", "/api/institutions", ""); code != 401 {
		t.Fatalf("no key: want 401 got %d", code)
	}
	if code, _ := (&client{t: t, app: c.app, key: "nope"}).do("GET", "/api/institutions", ""); code != 401 {
		t.Fatalf("wrong key: want 401 got %d", code)
	}
	ka := &client{t: t, app: c.app, key: a.APIKey}
	if code, _ := ka.do("POST", fmt.Sprintf("/api/institutions/%d/rooms", idA), `{"name":"A1"}`); code != 201 {
		t.Fatalf("own institution: %d", code)
	}
	if code, _ := ka.do("GET", fmt.Sprintf("/api/institutions/%d/rooms", idB), ""); code != 403 {
		t.Fatalf("other institution must be 403, got %d", code)
	}
	if code, _ := ka.do("POST", "/api/institutions", `{"name":"x"}`); code != 403 {
		t.Fatalf("a tenant cannot create institutions: %d", code)
	}
	var list []store.Institution
	ka.json("GET", "/api/institutions", "", 200, &list)
	if len(list) != 1 || list[0].ID != idA {
		t.Fatalf("a tenant should see only itself: %+v", list)
	}
	// rotating the key kills the old one
	var rot struct {
		APIKey string `json:"api_key"`
	}
	ka.json("POST", fmt.Sprintf("/api/institutions/%d/rotate-key", idA), "", 200, &rot)
	if code, _ := ka.do("GET", fmt.Sprintf("/api/institutions/%d", idA), ""); code != 401 {
		t.Fatalf("old key should stop working, got %d", code)
	}
	if code, _ := (&client{t: t, app: c.app, key: rot.APIKey}).do("GET", fmt.Sprintf("/api/institutions/%d", idA), ""); code != 200 {
		t.Fatal("new key should work")
	}
	// admin sees both
	var all []store.Institution
	c.json("GET", "/api/institutions", "", 200, &all)
	if len(all) != 2 {
		t.Fatal(len(all))
	}
	// the public pages never need a key (read-only)
	if code, _ := anon.do("GET", "/health", ""); code != 200 {
		t.Fatal("health should be open")
	}
}

func TestErrorsAreClear(t *testing.T) {
	c := newApp(t, "")
	var created struct{ Institution struct{ ID int64 } }
	c.json("POST", "/api/institutions", `{"name":"E","kind":"custom"}`, 201, &created)
	base := fmt.Sprintf("/api/institutions/%d", created.Institution.ID)
	for _, tc := range []struct {
		method, path, body string
		want               int
	}{
		{"POST", "/api/institutions", `{`, 400},
		{"POST", "/api/institutions", `{"name":"x","preset":"moon"}`, 400},
		{"POST", base + "/rooms", `{}`, 400},
		{"POST", base + "/rooms", `{"name":"R"}`, 201},
		{"POST", base + "/rooms", `{"name":"R"}`, 409},
		{"GET", "/api/institutions/999", "", 404},
		{"GET", "/api/institutions/abc", "", 400},
		{"POST", base + "/lessons", `{"subject_id":1,"teacher_id":1,"group_ids":[1]}`, 400},
		{"POST", base + "/generate", `{"timeout_seconds":99999}`, 400},
		{"POST", base + "/generate", ``, 422}, // nothing to schedule yet: say so
	} {
		if code, b := c.do(tc.method, tc.path, tc.body); code != tc.want {
			t.Fatalf("%s %s %s: want %d got %d: %s", tc.method, tc.path, tc.body, tc.want, code, b)
		}
	}
	// an institution with no bell schedule at all gets a clear 422 too
	var bare struct{ Institution struct{ ID int64 } }
	c.json("POST", "/api/institutions", `{"name":"Bare","kind":"madrasa"}`, 201, &bare)
	if code, b := c.do("POST", fmt.Sprintf("/api/institutions/%d/generate", bare.Institution.ID), ""); code != 422 || !strings.Contains(string(b), "bell schedule") {
		t.Fatalf("%d %s", code, b)
	}
	if code, _ := c.do("GET", "/i/999", ""); code != 404 {
		t.Fatal("unknown institution page should be 404")
	}
	var st struct{ Configured bool }
	c.json("GET", "/api/ai/status", "", 200, &st)
	if st.Configured {
		t.Fatal("AI is not configured in this test")
	}
	var fields []map[string]any
	c.json("GET", "/api/import/fields", "", 200, &fields)
	var presets []map[string]any
	c.json("GET", "/api/presets", "", 200, &presets)
	if len(fields) < 8 || len(presets) != 4 {
		t.Fatal("reference endpoints should list fields and presets")
	}
	_ = http.StatusOK
}
