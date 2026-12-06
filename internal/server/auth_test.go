package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/mrmhthegreat/timetable-generator/internal/api"
	"github.com/mrmhthegreat/timetable-generator/internal/auth"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

const pw = "correct-horse-1"

// secured builds an app in login mode: one administrator account exists, no ADMIN_KEY.
func secured(t *testing.T) (*client, *client) {
	t.Helper()
	c := newApp(t, "")
	hash, _ := auth.HashPassword(pw)
	if _, err := c.st.CreateUser(context.Background(), store.User{Username: "root", Role: store.RoleAdmin}, hash); err != nil {
		t.Fatal(err)
	}
	return c, c.loginAs("root", pw)
}

func (c *client) loginAs(user, password string) *client {
	c.t.Helper()
	var out struct{ Token string }
	anon := &client{t: c.t, app: c.app, st: c.st}
	anon.json("POST", "/api/auth/login", fmt.Sprintf(`{"username":%q,"password":%q}`, user, password), 200, &out)
	if !strings.HasPrefix(out.Token, "ses_") {
		c.t.Fatalf("no token for %s", user)
	}
	return &client{t: c.t, app: c.app, key: out.Token, st: c.st}
}

func (c *client) form(method, path string, v url.Values) (int, string, string) {
	c.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if c.cookie != "" {
		req.Header.Set("Cookie", c.cookie)
	}
	resp, err := c.app.Test(req, 30000)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header.Get("Location") + "\x00" + strings.Join(resp.Header.Values("Set-Cookie"), "\n")
}

// loc splits what form() returns into the redirect address and the cookies.
func loc(s string) string { return strings.SplitN(s, "\x00", 2)[0] }

func code(c *client, method, path, body string) int {
	c.t.Helper()
	n, _ := c.do(method, path, body)
	return n
}

// a small institution with a finished timetable; returns its id and the run id
func (c *client) seedSchool(name string) (inst, run int64) {
	c.t.Helper()
	var created struct{ Institution struct{ ID int64 } }
	c.json("POST", "/api/institutions", fmt.Sprintf(`{"name":%q,"kind":"school"}`, name), 201, &created)
	inst = created.Institution.ID
	base := fmt.Sprintf("/api/institutions/%d", inst)
	for _, n := range []string{"R1", "R2", "R3"} {
		c.json("POST", base+"/rooms", `{"name":"`+n+`"}`, 201, nil)
	}
	var ta, tb store.Teacher
	var ga, gb store.Group
	var s1, s2 store.Subject
	c.json("POST", base+"/teachers", `{"name":"Ms Khan"}`, 201, &ta)
	c.json("POST", base+"/teachers", `{"name":"Mr Ali"}`, 201, &tb)
	c.json("POST", base+"/groups", `{"name":"6-A","strength":20}`, 201, &ga)
	c.json("POST", base+"/groups", `{"name":"6-B","strength":20}`, 201, &gb)
	c.json("POST", base+"/subjects", `{"code":"MATH"}`, 201, &s1)
	c.json("POST", base+"/subjects", `{"code":"ENG"}`, 201, &s2)
	for _, g := range []store.Group{ga, gb} {
		c.json("POST", base+"/lessons", fmt.Sprintf(`{"subject_id":%d,"teacher_id":%d,"group_ids":[%d],"sessions_per_week":3}`, s1.ID, ta.ID, g.ID), 201, nil)
		c.json("POST", base+"/lessons", fmt.Sprintf(`{"subject_id":%d,"teacher_id":%d,"group_ids":[%d],"sessions_per_week":3}`, s2.ID, tb.ID, g.ID), 201, nil)
	}
	var r map[string]any
	c.json("POST", base+"/generate", `{"seed":2,"timeout_seconds":10,"workers":1}`, 202, &r)
	run = int64(r["id"].(float64))
	if done := c.waitRun(inst, run); done["status"] != "done" {
		c.t.Fatalf("%+v", done)
	}
	return inst, run
}

func TestLoginLogoutPassword(t *testing.T) {
	c := newApp(t, "")
	if code(c, "GET", "/api/institutions", "") != 200 {
		t.Fatal("with no users and no ADMIN_KEY the API is open")
	}
	_, admin := secured(t) // separate app
	anon := &client{t: t, app: admin.app, st: admin.st}
	if code(anon, "GET", "/api/institutions", "") != 401 {
		t.Fatal("creating the first user must close the API")
	}
	if code(anon, "POST", "/api/auth/login", `{"username":"root","password":"nope-nope-1"}`) != 401 {
		t.Fatal("wrong password")
	}
	if code(anon, "POST", "/api/auth/login", `{"username":"ghost","password":"nope-nope-1"}`) != 401 {
		t.Fatal("unknown user must look the same as a wrong password")
	}
	var me struct {
		Principal api.Principal
		User      store.User
	}
	admin.json("GET", "/api/auth/me", "", 200, &me)
	if me.Principal.Role != "admin" || me.Principal.Via != "session" || me.User.Username != "root" {
		t.Fatalf("%+v", me)
	}
	// logout kills the token
	old := admin.key
	admin.json("POST", "/api/auth/logout", "", 204, nil)
	if code(&client{t: t, app: admin.app, key: old}, "GET", "/api/institutions", "") != 401 {
		t.Fatal("a logged-out token must stop working")
	}
	// change password: wrong current refused, right one signs everything out and returns a fresh token
	a := admin.loginAs("root", pw)
	b := admin.loginAs("root", pw) // a second device
	if code(a, "POST", "/api/auth/password", `{"current_password":"wrong-wrong","new_password":"brand-new-pass-2"}`) != 401 {
		t.Fatal("wrong current password")
	}
	if code(a, "POST", "/api/auth/password", `{"current_password":"`+pw+`","new_password":"short"}`) != 400 {
		t.Fatal("weak new password")
	}
	var fresh struct{ Token string }
	a.json("POST", "/api/auth/password", `{"current_password":"`+pw+`","new_password":"brand-new-pass-2"}`, 200, &fresh)
	if code(b, "GET", "/api/institutions", "") != 401 || code(a, "GET", "/api/institutions", "") != 401 {
		t.Fatal("a password change must sign out every old login")
	}
	if code(&client{t: t, app: admin.app, key: fresh.Token}, "GET", "/api/institutions", "") != 200 {
		t.Fatal("the fresh token must work")
	}
	admin.loginAs("root", "brand-new-pass-2")
	if code(anon, "POST", "/api/auth/login", `{"username":"root","password":"`+pw+`"}`) != 401 {
		t.Fatal("the old password must be dead")
	}
}

func TestLoginThrottle(t *testing.T) {
	_, admin := secured(t)
	anon := &client{t: t, app: admin.app, st: admin.st}
	for i := 0; i < 5; i++ {
		if code(anon, "POST", "/api/auth/login", `{"username":"root","password":"wrong-wrong-1"}`) != 401 {
			t.Fatal("expected 401")
		}
	}
	n, _ := anon.do("POST", "/api/auth/login", `{"username":"root","password":"`+pw+`"}`)
	if n != 429 {
		t.Fatalf("after 5 failures even the right password must wait: %d", n)
	}
	// a different account is not affected
	hash, _ := auth.HashPassword(pw)
	admin.st.CreateUser(context.Background(), store.User{Username: "other", Role: store.RoleAdmin}, hash)
	anon.loginAs("other", pw)
}

func TestRolesMatrix(t *testing.T) {
	_, admin := secured(t)
	instA, runA := admin.seedSchool("School A")
	instB, _ := admin.seedSchool("School B")
	baseA := fmt.Sprintf("/api/institutions/%d", instA)
	for _, u := range []struct{ name, role string }{{"viewa", "viewer"}, {"edita", "editor"}, {"owna", "owner"}} {
		admin.json("POST", baseA+"/users", fmt.Sprintf(`{"username":%q,"password":%q,"role":%q}`, u.name, pw, u.role), 201, nil)
	}
	viewer, editor, owner := admin.loginAs("viewa", pw), admin.loginAs("edita", pw), admin.loginAs("owna", pw)

	type tc struct {
		name                  string
		method, path          string
		body                  string
		viewer, editor, owner int // expected status per role
	}
	roomBody := `{"name":"NewRoom"}`
	n := 0
	for _, x := range []tc{
		{"read data", "GET", baseA + "/rooms", "", 200, 200, 200},
		{"read timetable", "GET", fmt.Sprintf("%s/runs/%d/entries", baseA, runA), "", 200, 200, 200},
		{"export", "GET", baseA + "/export?format=xlsx", "", 200, 200, 200},
		{"change data", "POST", baseA + "/rooms", "", 403, 201, 201},
		{"generate", "POST", baseA + "/precheck", "", 403, 200, 200},
		{"hand-edit", "POST", fmt.Sprintf("%s/runs/%d/edits", baseA, runA), `{"edits":[]}`, 403, 400, 400}, // 400 = allowed, but empty
		{"copy a run", "POST", fmt.Sprintf("%s/runs/%d/copy", baseA, runA), "", 403, 201, 201},
		{"list users", "GET", baseA + "/users", "", 403, 403, 200},
		{"audit trail", "GET", baseA + "/audit", "", 403, 403, 200},
		{"institution settings", "PATCH", baseA, `{"meta":{"x":"y"}}`, 403, 403, 200},
		{"approve", "POST", fmt.Sprintf("%s/runs/%d/approve", baseA, runA), "", 403, 403, 200},
		{"see approval", "GET", baseA + "/approval", "", 403, 403, 200},
		{"rotate key", "POST", baseA + "/rotate-key", "", 403, 403, 400}, // 400 = allowed, but keys are off in this mode
		{"another institution", "GET", fmt.Sprintf("/api/institutions/%d/rooms", instB), "", 403, 403, 403},
		{"create institution", "POST", "/api/institutions", `{"name":""}`, 403, 403, 403}, // empty name: admins get 400, i.e. allowed but invalid
		{"all users", "GET", "/api/users", "", 403, 403, 403},
	} {
		for _, who := range []struct {
			c    *client
			name string
			want int
		}{{viewer, "viewer", x.viewer}, {editor, "editor", x.editor}, {owner, "owner", x.owner}} {
			n++
			body := x.body
			if x.name == "change data" {
				body = fmt.Sprintf(`{"name":"%s-%d"}`, roomBody[9:12], n)
			}
			if got := code(who.c, x.method, x.path, body); got != who.want {
				t.Errorf("%s as %s: want %d got %d", x.name, who.name, who.want, got)
			}
		}
		n++
		abody := x.body
		if x.name == "change data" {
			abody = fmt.Sprintf(`{"name":"Adm-%d"}`, n)
		}
		if got := code(admin, x.method, x.path, abody); got == 401 || got == 403 {
			t.Errorf("%s as admin: must be allowed, got %d", x.name, got)
		}
	}
	// the listing is scoped too
	var list []store.Institution
	viewer.json("GET", "/api/institutions", "", 200, &list)
	if len(list) != 1 || list[0].ID != instA {
		t.Fatalf("a viewer sees only their own institution: %+v", list)
	}
	admin.json("GET", "/api/institutions", "", 200, &list)
	if len(list) != 2 {
		t.Fatal(len(list))
	}
}

func TestUserManagementIsScoped(t *testing.T) {
	_, admin := secured(t)
	instA, _ := admin.seedSchool("A")
	instB, _ := admin.seedSchool("B")
	var ownerA, userB store.User
	admin.json("POST", fmt.Sprintf("/api/institutions/%d/users", instA), `{"username":"ownera","password":"`+pw+`","role":"owner"}`, 201, &ownerA)
	admin.json("POST", fmt.Sprintf("/api/institutions/%d/users", instB), `{"username":"userb","password":"`+pw+`","role":"editor"}`, 201, &userB)
	oa := admin.loginAs("ownera", pw)
	baseA := fmt.Sprintf("/api/institutions/%d", instA)

	if code(oa, "POST", baseA+"/users", `{"username":"boss","password":"`+pw+`","role":"admin"}`) != 400 {
		t.Fatal("an owner must not create administrators")
	}
	if code(oa, "POST", baseA+"/users", `{"username":"ownera","password":"`+pw+`","role":"viewer"}`) != 409 {
		t.Fatal("usernames are unique")
	}
	if code(oa, "POST", baseA+"/users", `{"username":"weakling","password":"123","role":"viewer"}`) != 400 {
		t.Fatal("weak password")
	}
	var ed store.User
	oa.json("POST", baseA+"/users", `{"username":"edit1","password":"`+pw+`","role":"editor","display_name":"Mr Edit"}`, 201, &ed)
	// cannot touch another institution's user (404, not 403: do not even confirm they exist)
	for _, m := range []string{"PATCH", "DELETE"} {
		if got := code(oa, m, fmt.Sprintf("%s/users/%d", baseA, userB.ID), `{"role":"viewer"}`); got != 404 {
			t.Fatalf("%s another institution's user: %d", m, got)
		}
	}
	// cannot lock yourself out or escalate
	if code(oa, "PATCH", fmt.Sprintf("%s/users/%d", baseA, ownerA.ID), `{"active":false}`) != 400 || code(oa, "DELETE", fmt.Sprintf("%s/users/%d", baseA, ownerA.ID), "") != 400 {
		t.Fatal("an owner must not switch off or delete themselves")
	}
	if code(oa, "PATCH", fmt.Sprintf("%s/users/%d", baseA, ed.ID), `{"role":"admin"}`) != 400 {
		t.Fatal("no promotion to admin by an owner")
	}
	// deactivating logs the person out immediately; reactivating + password reset lets them back in
	e1 := admin.loginAs("edit1", pw)
	if code(e1, "GET", baseA+"/rooms", "") != 200 {
		t.Fatal("editor can read")
	}
	oa.json("PATCH", fmt.Sprintf("%s/users/%d", baseA, ed.ID), `{"active":false}`, 204, nil)
	if code(e1, "GET", baseA+"/rooms", "") != 401 {
		t.Fatal("a deactivated user's login must stop working at once")
	}
	if code(&client{t: t, app: admin.app}, "POST", "/api/auth/login", `{"username":"edit1","password":"`+pw+`"}`) != 401 {
		t.Fatal("a deactivated user cannot log in")
	}
	oa.json("PATCH", fmt.Sprintf("%s/users/%d", baseA, ed.ID), `{"active":true,"new_password":"reset-by-owner-1","role":"viewer"}`, 204, nil)
	v := admin.loginAs("edit1", "reset-by-owner-1")
	if code(v, "POST", baseA+"/rooms", `{"name":"x"}`) != 403 {
		t.Fatal("the role change to viewer must apply")
	}
	var users []store.User
	oa.json("GET", baseA+"/users", "", 200, &users)
	if len(users) != 2 {
		t.Fatalf("an owner lists only their own people: %+v", users)
	}
	oa.json("DELETE", fmt.Sprintf("%s/users/%d", baseA, ed.ID), "", 204, nil)
	// the audit trail has it all
	var rows []store.AuditRow
	oa.json("GET", baseA+"/audit?limit=50", "", 200, &rows)
	seen := map[string]bool{}
	for _, r := range rows {
		seen[r.Action] = true
	}
	for _, want := range []string{"user.create", "user.update", "user.delete", "auth.login"} {
		if !seen[want] {
			t.Fatalf("audit trail is missing %q: %v", want, seen)
		}
	}
}

func TestAdminKeyAndUsersCoexist(t *testing.T) {
	c := newApp(t, "admin-secret")
	hash, _ := auth.HashPassword(pw)
	c.st.CreateUser(context.Background(), store.User{Username: "root", Role: store.RoleAdmin}, hash)
	var created struct {
		Institution struct{ ID int64 }
		APIKey      string `json:"api_key"`
	}
	c.json("POST", "/api/institutions", `{"name":"K","kind":"school"}`, 201, &created)
	if created.APIKey == "" {
		t.Fatal("with ADMIN_KEY set, an institution gets a machine key")
	}
	tenant := &client{t: t, app: c.app, key: created.APIKey}
	if code(tenant, "GET", fmt.Sprintf("/api/institutions/%d/rooms", created.Institution.ID), "") != 200 {
		t.Fatal("tenant key works")
	}
	if code(tenant, "GET", "/api/users", "") != 403 {
		t.Fatal("a tenant key is not an administrator")
	}
	person := c.loginAs("root", pw)
	if code(person, "GET", "/api/users", "") != 200 {
		t.Fatal("a logged-in admin works")
	}
	if code(&client{t: t, app: c.app}, "GET", "/api/institutions", "") != 401 {
		t.Fatal("no credentials = refused")
	}
}

// ---- hand-editing over HTTP ----

func TestEditingOverHTTP(t *testing.T) {
	_, admin := secured(t)
	inst, run := admin.seedSchool("Edit HTTP")
	base := fmt.Sprintf("/api/institutions/%d", inst)
	admin.json("POST", base+"/users", `{"username":"editor1","password":"`+pw+`","role":"editor"}`, 201, nil)
	ed := admin.loginAs("editor1", pw)

	var entries []store.EntryView
	ed.json("GET", fmt.Sprintf("%s/runs/%d/entries", base, run), "", 200, &entries)
	if len(entries) != 12 {
		t.Fatalf("%d entries", len(entries))
	}
	e := entries[0]
	var alts []struct {
		Day, Start int
		DayName    string   `json:"day_name"`
		RoomName   string   `json:"room_name"`
		RuleBreaks []string `json:"rule_breaks"`
	}
	ed.json("GET", fmt.Sprintf("%s/runs/%d/entries/%d/alternatives", base, run, e.ID), "", 200, &alts)
	if len(alts) == 0 || alts[0].DayName == "" {
		t.Fatalf("%+v", alts)
	}

	// copy first (the original stays safe), then edit the copy
	var cp store.Run
	ed.json("POST", fmt.Sprintf("%s/runs/%d/copy", base, run), "", 201, &cp)
	var copyEntries []store.EntryView
	ed.json("GET", fmt.Sprintf("%s/runs/%d/entries", base, cp.ID), "", 200, &copyEntries)
	target := copyEntries[0]
	mv := fmt.Sprintf(`{"edits":[{"op":"move","entry_id":%d,"day":%d,"start":%d}]}`, target.ID, alts[0].Day, alts[0].Start)
	var res struct {
		Run      store.Run
		Warnings []any
	}
	ed.json("POST", fmt.Sprintf("%s/runs/%d/edits", base, cp.ID), mv, 200, &res)
	if res.Run.Status != "done" || len(res.Warnings) != 0 {
		t.Fatalf("%+v", res)
	}
	var after []store.EntryView
	ed.json("GET", fmt.Sprintf("%s/runs/%d/entries", base, cp.ID), "", 200, &after)
	moved := 0
	for _, x := range after {
		if x.Source == "manual" {
			moved++
		}
	}
	if moved != 1 {
		t.Fatalf("exactly one session should be marked manual, got %d", moved)
	}
	var val struct {
		Valid, Complete bool
		Problems        []string
	}
	ed.json("GET", fmt.Sprintf("%s/runs/%d/validate", base, cp.ID), "", 200, &val)
	if !val.Valid || !val.Complete {
		t.Fatalf("%+v", val)
	}
	_ = val

	// a clash: both of Ms Khan's sessions at once
	var khan []store.EntryView
	for _, x := range after {
		if x.TeacherName == "Ms Khan" {
			khan = append(khan, x)
		}
	}
	clash := fmt.Sprintf(`{"edits":[{"op":"move","entry_id":%d,"day":%d,"start":%d}],"force":true}`, khan[0].ID, khan[1].Day, khan[1].Start)
	n, b := ed.do("POST", fmt.Sprintf("%s/runs/%d/edits", base, cp.ID), clash)
	var rej struct {
		Error      string
		CanForce   bool `json:"can_force"`
		Violations []struct{ Kind, Message string }
	}
	json.Unmarshal(b, &rej)
	if n != 422 || rej.CanForce || len(rej.Violations) == 0 || !strings.Contains(rej.Violations[0].Message, "Ms Khan") {
		t.Fatalf("%d %s", n, b)
	}

	// delete, then see it under "unplaced" with a place to put it
	ed.json("POST", fmt.Sprintf("%s/runs/%d/edits", base, cp.ID), fmt.Sprintf(`{"edits":[{"op":"delete","entry_id":%d}]}`, khan[0].ID), 200, &res)
	if res.Run.Status != "partial" {
		t.Fatalf("%+v", res.Run)
	}
	var missing []struct {
		LessonID int64 `json:"lesson_id"`
		Missing  int
	}
	ed.json("GET", fmt.Sprintf("%s/runs/%d/unplaced", base, cp.ID), "", 200, &missing)
	if len(missing) != 1 || missing[0].Missing != 1 {
		t.Fatalf("%+v", missing)
	}
	var opts []struct{ Day, Start int }
	ed.json("GET", fmt.Sprintf("%s/runs/%d/lessons/%d/options", base, cp.ID, missing[0].LessonID), "", 200, &opts)
	if len(opts) == 0 {
		t.Fatal("expected somewhere to place it")
	}
	ed.json("POST", fmt.Sprintf("%s/runs/%d/edits", base, cp.ID),
		fmt.Sprintf(`{"edits":[{"op":"add","lesson_id":%d,"day":%d,"start":%d}]}`, missing[0].LessonID, opts[0].Day, opts[0].Start), 200, &res)
	if res.Run.Status != "done" {
		t.Fatalf("%+v", res.Run)
	}

	// approval locks the copy; the original was never touched
	admin.json("POST", fmt.Sprintf("%s/runs/%d/approve", base, cp.ID), `{"approved_by":"Principal"}`, 200, nil)
	if n, b := ed.do("POST", fmt.Sprintf("%s/runs/%d/edits", base, cp.ID), mv); n != 409 || !strings.Contains(string(b), "locked") {
		t.Fatalf("%d %s", n, b)
	}
	var orig []store.EntryView
	ed.json("GET", fmt.Sprintf("%s/runs/%d/entries", base, run), "", 200, &orig)
	for _, x := range orig {
		if x.Source != "solver" {
			t.Fatal("the original run must not have been edited")
		}
	}
	// editors cannot edit someone else's run id through their own institution path
	other, otherRun := admin.seedSchool("Other")
	_ = other
	if n, _ := ed.do("POST", fmt.Sprintf("%s/runs/%d/edits", base, otherRun), mv); n != 404 {
		t.Fatalf("a run of another institution must look like it does not exist: %d", n)
	}
}

// ---- export over HTTP ----

func TestExportOverHTTP(t *testing.T) {
	_, admin := secured(t)
	inst, _ := admin.seedSchool("Export HTTP")
	base := fmt.Sprintf("/api/institutions/%d/export", inst)
	for _, tc := range []struct{ q, ctype, magic string }{
		{"?format=pdf", "application/pdf", "%PDF-"},
		{"?format=xlsx&scope=teachers", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "PK"},
		{"?format=pdf&scope=rooms", "application/pdf", "%PDF-"},
	} {
		req := httptest.NewRequest("GET", base+tc.q, nil)
		req.Header.Set("X-API-Key", admin.key)
		resp, err := admin.app.Test(req, 30000)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != tc.ctype || !strings.HasPrefix(string(b), tc.magic) ||
			!regexp.MustCompile(`attachment; filename="export-http-[a-z]+\.(pdf|xlsx)"`).MatchString(resp.Header.Get("Content-Disposition")) {
			t.Fatalf("%s: %d %s %s %q", tc.q, resp.StatusCode, resp.Header.Get("Content-Type"), resp.Header.Get("Content-Disposition"), b[:min(len(b), 8)])
		}
	}
	for _, q := range []string{"?format=docx", "?format=pdf&scope=cats"} {
		if n, _ := admin.do("GET", base+q, ""); n != 400 {
			t.Fatalf("%s: want 400 got %d", q, n)
		}
	}
	if n, _ := admin.do("GET", base+"?format=pdf&scope=teachers&id=99999", ""); n != 404 {
		t.Fatalf("unknown teacher: %d", n)
	}
	if n, _ := (&client{t: t, app: admin.app}).do("GET", base+"?format=pdf", ""); n != 401 {
		t.Fatalf("exports need a login in secured mode: %d", n)
	}
}

// ---- the web pages ----

var csrfRe = regexp.MustCompile(`name="csrf" value="([0-9a-f]+)"`)

func (c *client) webLogin(user, password string) *client {
	c.t.Helper()
	status, _, loc := c.form("POST", "/login", url.Values{"username": {user}, "password": {password}, "next": {"/"}})
	parts := strings.SplitN(loc, "\x00", 2)
	if status != 302 || !strings.Contains(parts[1], "tt_session=ses_") {
		c.t.Fatalf("web login for %s failed: %d %q", user, status, loc)
	}
	if ck := parts[1]; !strings.Contains(ck, "HttpOnly") || !strings.Contains(ck, "SameSite=Lax") {
		c.t.Fatalf("session cookie must be HttpOnly and SameSite=Lax: %s", ck)
	}
	cookie := strings.SplitN(parts[1], ";", 2)[0]
	return &client{t: c.t, app: c.app, st: c.st, cookie: cookie}
}

func TestPrivatePagesNeedLogin(t *testing.T) {
	_, admin := secured(t)
	pub, _ := admin.seedSchool("Public School")
	priv, run := admin.seedSchool("Private School")
	admin.json("PATCH", fmt.Sprintf("/api/institutions/%d", priv), `{"public_pages":false}`, 200, nil)
	admin.json("POST", fmt.Sprintf("/api/institutions/%d/users", priv), `{"username":"parent","password":"`+pw+`","role":"viewer"}`, 201, nil)
	admin.json("POST", fmt.Sprintf("/api/institutions/%d/users", pub), `{"username":"stranger","password":"`+pw+`","role":"viewer"}`, 201, nil)

	anon := &client{t: t, app: admin.app, st: admin.st}
	if n, _ := anon.do("GET", fmt.Sprintf("/i/%d/view?type=all", pub), ""); n != 200 {
		t.Fatal("public pages stay public")
	}
	for _, p := range []string{fmt.Sprintf("/i/%d", priv), fmt.Sprintf("/i/%d/view?type=all", priv), fmt.Sprintf("/i/%d/export?format=pdf", priv), fmt.Sprintf("/i/%d/runs/%d", priv, run)} {
		status, _, loc := anon.form("GET", p, nil)
		if status != 302 || !strings.HasPrefix(loc, "/login?next=") {
			t.Fatalf("%s should redirect to the login page: %d %q", p, status, loc)
		}
	}
	_, body := anon.do("GET", "/", "")
	if strings.Contains(string(body), "Private School") || !strings.Contains(string(body), "Public School") {
		t.Fatal("the home page must not list a private institution to strangers")
	}

	parent := anon.webLogin("parent", pw)
	if n, b := parent.do("GET", fmt.Sprintf("/i/%d/view?type=all", priv), ""); n != 200 || !strings.Contains(string(b), "Private School") || !strings.Contains(string(b), "Sign out") {
		t.Fatalf("a member can open the pages: %d", n)
	}
	if n, b := parent.do("GET", fmt.Sprintf("/i/%d/export?format=pdf", priv), ""); n != 200 || !strings.HasPrefix(string(b), "%PDF") {
		t.Fatalf("a member can download: %d", n)
	}
	_, b := parent.do("GET", "/", "")
	if !strings.Contains(string(b), "Private School") {
		t.Fatal("a member sees their private institution on the home page")
	}
	// a member of ANOTHER institution is refused
	stranger := anon.webLogin("stranger", pw)
	if n, _ := stranger.do("GET", fmt.Sprintf("/i/%d", priv), ""); n != 403 {
		t.Fatalf("another institution's member must get 403, got %d", n)
	}
	// a viewer cannot reach the edit screens
	if n, _ := parent.do("GET", fmt.Sprintf("/i/%d/runs/%d/edit", priv, run), ""); n != 403 {
		t.Fatalf("a viewer must not edit: %d", n)
	}
	// wrong password, redirect safety, logout
	if status, page, _ := anon.form("POST", "/login", url.Values{"username": {"parent"}, "password": {"nope-nope-1"}}); status != 401 || !strings.Contains(page, "Wrong username or password") {
		t.Fatalf("%d", status)
	}
	if status, _, loc := anon.form("POST", "/login", url.Values{"username": {"parent"}, "password": {pw}, "next": {"//evil.example.com/x"}}); status != 302 || strings.HasPrefix(loc, "//evil") || !strings.HasPrefix(loc, "/\x00") {
		t.Fatalf("an off-site redirect must be refused: %d %q", status, loc)
	}
	status, _, loc := parent.form("POST", "/logout", nil)
	if status != 302 || !strings.Contains(loc, "tt_session=;") && !strings.Contains(loc, "tt_session=; ") {
		t.Fatalf("logout should clear the cookie: %d %q", status, loc)
	}
	if n, _ := parent.do("GET", fmt.Sprintf("/i/%d", priv), ""); n != 302 {
		t.Fatal("after logout the old cookie must no longer work")
	}
}

func TestWebLoginThrottle(t *testing.T) {
	_, admin := secured(t)
	anon := &client{t: t, app: admin.app, st: admin.st}
	for i := 0; i < 5; i++ {
		anon.form("POST", "/login", url.Values{"username": {"root"}, "password": {"wrong-wrong-1"}})
	}
	if status, page, _ := anon.form("POST", "/login", url.Values{"username": {"root"}, "password": {pw}}); status != 429 || !strings.Contains(page, "Too many") {
		t.Fatalf("%d", status)
	}
	// and it is the SAME counter as the API's: the API door is shut too
	if n, _ := anon.do("POST", "/api/auth/login", `{"username":"root","password":"`+pw+`"}`); n != 429 {
		t.Fatalf("the throttle must be shared between the web and the API: %d", n)
	}
}

func TestWebEditScreens(t *testing.T) {
	_, admin := secured(t)
	inst, run := admin.seedSchool("Web Edit")
	base := fmt.Sprintf("/api/institutions/%d", inst)
	admin.json("POST", base+"/users", `{"username":"webed","password":"`+pw+`","role":"editor"}`, 201, nil)
	ed := (&client{t: t, app: admin.app, st: admin.st}).webLogin("webed", pw)

	editURL := fmt.Sprintf("/i/%d/runs/%d/edit?type=all", inst, run)
	n, b := ed.do("GET", editURL, "")
	page := string(b)
	if n != 200 || !strings.Contains(page, "move") || !strings.Contains(page, "MATH") {
		t.Fatalf("%d", n)
	}
	var entries []store.EntryView
	admin.json("GET", fmt.Sprintf("%s/runs/%d/entries", base, run), "", 200, &entries)
	e := entries[0]
	moveURL := fmt.Sprintf("/i/%d/runs/%d/entries/%d/move", inst, run, e.ID)
	n, b = ed.do("GET", moveURL, "")
	page = string(b)
	m := csrfRe.FindStringSubmatch(page)
	if n != 200 || m == nil || !strings.Contains(page, "Where it can go") || !strings.Contains(page, "Monday") {
		t.Fatalf("%d %v", n, m)
	}
	csrf := m[1]
	dayRe := regexp.MustCompile(`name="day" value="(\d+)"><input type="hidden" name="start" value="(\d+)"><input type="hidden" name="room" value="(\d+)"`)
	opt := dayRe.FindStringSubmatch(page)
	if opt == nil {
		t.Fatal("no option form found")
	}

	// a form without the CSRF token is refused and changes nothing
	if status, _, _ := ed.form("POST", moveURL, url.Values{"day": {opt[1]}, "start": {opt[2]}, "room": {opt[3]}}); status != 403 {
		t.Fatalf("missing CSRF token must be refused: %d", status)
	}
	if status, _, _ := ed.form("POST", moveURL, url.Values{"day": {opt[1]}, "start": {opt[2]}, "room": {opt[3]}, "csrf": {"0000"}}); status != 403 {
		t.Fatal("wrong CSRF token must be refused")
	}
	var unchanged []store.Entry
	admin.json("GET", fmt.Sprintf("%s/runs/%d/entries", base, run), "", 200, &unchanged)
	for _, x := range unchanged {
		if x.Source != "solver" {
			t.Fatal("a refused form must change nothing")
		}
	}
	// the real thing
	status, _, where := ed.form("POST", moveURL, url.Values{"day": {opt[1]}, "start": {opt[2]}, "room": {opt[3]}, "csrf": {csrf}, "next": {editURL}})
	if status != 302 || !strings.Contains(where, "/edit") || !strings.Contains(where, "msg=") {
		t.Fatalf("%d %q", status, where)
	}
	var moved []store.EntryView
	admin.json("GET", fmt.Sprintf("%s/runs/%d/entries", base, run), "", 200, &moved)
	cnt := 0
	for _, x := range moved {
		if x.Source == "manual" {
			cnt++
			if fmt.Sprint(x.Day) != opt[1] || fmt.Sprint(x.Start) != opt[2] {
				t.Fatalf("moved to the wrong place: %+v", x)
			}
		}
	}
	if cnt != 1 {
		t.Fatalf("one manual session expected, got %d", cnt)
	}
	_, b = ed.do("GET", loc(where), "")
	if !strings.Contains(string(b), "edited") {
		t.Fatal("an edited session should be marked on the page")
	}

	// a clash shows the reason, in names, and offers no "apply anyway"
	var khan []store.EntryView
	for _, x := range moved {
		if x.TeacherName == "Ms Khan" {
			khan = append(khan, x)
		}
	}
	status, page, _ = ed.form("POST", fmt.Sprintf("/i/%d/runs/%d/entries/%d/move", inst, run, khan[0].ID), url.Values{
		"day": {fmt.Sprint(khan[1].Day)}, "start": {fmt.Sprint(khan[1].Start)}, "csrf": {csrf}})
	if status != 422 || !strings.Contains(page, "Ms Khan") || strings.Contains(page, "Apply anyway") {
		t.Fatalf("%d", status)
	}

	// remove, then place from the "still to place" list
	if status, _, _ := ed.form("POST", fmt.Sprintf("/i/%d/runs/%d/entries/%d/remove", inst, run, khan[0].ID), url.Values{"csrf": {csrf}}); status != 302 {
		t.Fatalf("%d", status)
	}
	_, b = ed.do("GET", editURL, "")
	pl := regexp.MustCompile(`/i/\d+/runs/\d+/lessons/(\d+)/place`).FindStringSubmatch(string(b))
	if pl == nil {
		t.Fatal("the removed session should be listed under 'still to place'")
	}
	placeURL := fmt.Sprintf("/i/%d/runs/%d/lessons/%s/place", inst, run, pl[1])
	_, b = ed.do("GET", placeURL, "")
	opt = dayRe.FindStringSubmatch(string(b))
	if opt == nil {
		t.Fatal("no place options")
	}
	if status, _, _ := ed.form("POST", placeURL, url.Values{"day": {opt[1]}, "start": {opt[2]}, "room": {opt[3]}, "csrf": {csrf}}); status != 302 {
		t.Fatalf("%d", status)
	}
	var run2 store.Run
	admin.json("GET", fmt.Sprintf("%s/runs/%d", base, run), "", 200, &run2)
	if run2.Status != "done" {
		t.Fatalf("%+v", run2)
	}

	// approved runs are locked; the page offers a copy instead
	admin.json("POST", fmt.Sprintf("%s/runs/%d/approve", base, run), `{"approved_by":"HOD"}`, 200, nil)
	_, b = ed.do("GET", editURL, "")
	if !strings.Contains(string(b), "locked") || !strings.Contains(string(b), "Make an editable copy") || strings.Contains(string(b), "✎ move") {
		t.Fatal("an approved run must show as locked, with no move links")
	}
	status, _, where = ed.form("POST", fmt.Sprintf("/i/%d/runs/%d/copy", inst, run), url.Values{"csrf": {csrf}})
	if status != 302 || !regexp.MustCompile(`/runs/\d+/edit`).MatchString(where) {
		t.Fatalf("%d %q", status, where)
	}
	// a viewer-only visitor with no login is bounced to the login page
	if status, _, w := (&client{t: t, app: admin.app}).form("GET", editURL, nil); status != 302 || !strings.HasPrefix(w, "/login") {
		t.Fatalf("%d %q", status, w)
	}
}

func TestHomeAndInstitutionPagesLinkDownloads(t *testing.T) {
	_, admin := secured(t)
	inst, _ := admin.seedSchool("Links")
	anon := &client{t: t, app: admin.app, st: admin.st}
	_, b := anon.do("GET", fmt.Sprintf("/i/%d", inst), "")
	for _, want := range []string{"All classes (PDF)", "All teachers (Excel)", "export?format=pdf"} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("institution page is missing %q", want)
		}
	}
	var groups []store.Group
	admin.json("GET", fmt.Sprintf("/api/institutions/%d/groups", inst), "", 200, &groups)
	_, b = anon.do("GET", fmt.Sprintf("/i/%d/view?type=group&id=%d", inst, groups[0].ID), "")
	if !strings.Contains(string(b), "scope=groups") || !strings.Contains(string(b), "Download (Excel)") {
		t.Fatal("a class page links to its own download")
	}
}
