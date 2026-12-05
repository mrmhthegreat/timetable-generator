// Package web renders the HTML pages: the institution list, the
// weekly timetable grid (by class, teacher or room), free-time views,
// the 3-way check, run reports, the hand-editing screens, the login
// form, and the /admin installation-wide dashboard.
//
// Pages are server-rendered Go html/template files embedded at build
// time (templates/*.html). They share base.html which defines the
// shell, top bar and CSS; the timetable grid CSS is in its own block
// and is intentionally left untouched when the shell is restyled.
//
// Pages never write to the database directly — they read through
// Store and call into service for hand-edits, the same code paths
// the JSON API uses.
package web

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/mrmhthegreat/timetable-generator/internal/ai"
	"github.com/mrmhthegreat/timetable-generator/internal/auth"
	"github.com/mrmhthegreat/timetable-generator/internal/grid"
	"github.com/mrmhthegreat/timetable-generator/internal/mail"
	"github.com/mrmhthegreat/timetable-generator/internal/service"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

//go:embed templates/*.html
var tplFS embed.FS

// Version is shown in the admin dashboard; main sets it from the build.
var Version = "dev"

type Web struct {
	Store      *store.Store
	Gen        *service.Generator
	Throttle   *auth.Throttle
	SessionTTL time.Duration
	AI         *ai.Ollama // nil = AI not configured; /admin shows it as "Off"

	// AdminOK says whether this request may use administrator powers (IP/country/city lock). nil = always.
	AdminOK func(*fiber.Ctx) bool
	// RequireLogin makes every page need a sign-in, whatever each institution's public_pages says.
	RequireLogin bool

	// Mailer and PublicURL turn on password reset by email (both must be set).
	Mailer    *mail.Mailer
	PublicURL string
}

func (w *Web) adminOK(c *fiber.Ctx) bool { return w.AdminOK == nil || w.AdminOK(c) }

func csrfToken(sessionToken string) string { return auth.CSRFToken(sessionToken) }

func (w *Web) Register(r fiber.Router) {
	r.Get("/", w.index)
	r.Get("/i/:id", w.institution)
	r.Get("/i/:id/view", w.view)
	r.Get("/i/:id/free", w.free)
	r.Get("/i/:id/check", w.check)
	r.Get("/i/:id/runs/:runId", w.runPage)
	r.Get("/i/:id/export", w.export)

	r.Get("/login", w.loginForm)
	r.Post("/login", w.login)
	r.Post("/logout", w.logout)
	r.Get("/lang/:code", w.setLang)
	r.Get("/forgot", w.forgotForm)
	r.Post("/forgot", w.forgot)
	r.Get("/reset", w.resetForm)
	r.Post("/reset", w.reset)

	// /admin: installation-wide dashboard for administrators.
	r.Get("/admin", w.adminPage)

	// hand-editing (needs a signed-in editor)
	r.Get("/i/:id/runs/:runId/edit", w.editPage)
	r.Get("/i/:id/runs/:runId/entries/:eid/move", w.movePage)
	r.Post("/i/:id/runs/:runId/entries/:eid/move", w.doMove)
	r.Post("/i/:id/runs/:runId/entries/:eid/remove", w.doRemove)
	r.Get("/i/:id/runs/:runId/lessons/:lid/place", w.placePage)
	r.Post("/i/:id/runs/:runId/lessons/:lid/place", w.doPlace)
	r.Post("/i/:id/runs/:runId/copy", w.doCopy)
	r.Post("/i/:id/runs/:runId/undo", w.doUndo)
	r.Get("/i/:id/runs/:runId/substitutes", w.substitutesPage)
}

// ---- page models ----

type Advice struct {
	Summary     string   `json:"summary"`
	Suggestions []string `json:"suggestions"`
}
type RunReport struct {
	Precheck []struct{ Severity, Message string } `json:"precheck"`
	Summary  []service.ReasonGroup                `json:"summary"`
	Attempts int                                  `json:"attempts"`
	AI       *struct {
		Used   bool            `json:"used"`
		Hints  int             `json:"hints_applied"`
		Advice json.RawMessage `json:"advice"`
		Error  string          `json:"error"`
	} `json:"ai"`
}
type Page struct {
	Inst     store.Institution
	Banner   []string
	Grids    []grid.Grid
	Note     string
	Mode     string
	Profile  string
	Profiles []string
	Groups   []store.Group
	Teach    []store.Teacher
	Rooms    []store.Room
	Runs     []store.Run
	Insts    []store.Institution
	Run      store.Run
	Report   RunReport
	Advice   *Advice

	User      *store.User
	CSRF      string
	Edit      bool // show move links
	Locked    bool // run is approved
	Next      string
	Notice    string
	Error     string
	Username  string
	Errors    []string
	CanForce  bool
	Entry     *store.EntryView
	Lesson    *service.MissingSession
	Pending   *service.EditOp
	Options   []DayOptions
	Missing   []service.MissingSession
	Downloads []Link
	CanEdit   bool
	Type      string
	TypeID    int64
	CanReset  bool
	Undo      int // how many hand edits can still be undone
	Days      []string
	DayIdx    int
	Subs      []service.SubSession
	Searched  bool

	// Plain skips the top bar (used by the login page, which is its own layout).
	Plain bool `json:"-"`
}

type Link struct{ Label, URL string }

// ---- helpers ----

func (w *Web) render(c *fiber.Ctx, name string, data any) error {
	var buf bytes.Buffer
	if err := tpls[langFor(c)].ExecuteTemplate(&buf, name, data); err != nil {
		return c.Status(500).SendString("template error")
	}
	c.Type("html", "utf-8")
	return c.Send(buf.Bytes())
}

func (w *Web) fail(c *fiber.Ctx, err error) error {
	var frozen service.FrozenError
	if errors.As(err, &frozen) {
		return c.Status(423).SendString(frozen.Error())
	}
	if errors.Is(err, store.ErrNotFound) {
		return c.Status(404).SendString("Not found — or no finished timetable has been generated yet.")
	}
	return c.Status(500).SendString("something went wrong")
}

func (w *Web) inst(c *fiber.Ctx) (store.Institution, error) {
	id, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil {
		return store.Institution{}, store.ErrNotFound
	}
	return w.Store.GetInstitution(c.UserContext(), id)
}

type base struct {
	inst     store.Institution
	periods  []store.Period
	profile  string
	profiles []string
}

// loadBase fetches the institution, its bell schedule and the profile to show
// (?profile= overrides the institution's active one).
func (w *Web) loadBase(c *fiber.Ctx) (base, error) {
	var b base
	var err error
	if b.inst, err = w.inst(c); err != nil {
		return b, err
	}
	if b.periods, err = w.Store.ListPeriods(c.UserContext(), b.inst.ID); err != nil {
		return b, err
	}
	b.profiles = store.ProfileNames(b.periods)
	b.profile = b.inst.ActiveProfile
	if q := c.Query("profile"); q != "" {
		b.profile = q
	}
	return b, nil
}

func (w *Web) pickRun(ctx context.Context, c *fiber.Ctx, inst store.Institution) (store.Run, []string, error) {
	return service.PickRun(ctx, w.Store, inst, int64(c.QueryInt("run", 0)))
}

type lists struct {
	groups []store.Group
	teach  []store.Teacher
	rooms  []store.Room
}

func (w *Web) loadLists(ctx context.Context, instID int64) (l lists, err error) {
	if l.groups, err = w.Store.ListGroups(ctx, instID); err != nil {
		return
	}
	if l.teach, err = w.Store.ListTeachers(ctx, instID); err != nil {
		return
	}
	l.rooms, err = w.Store.ListRooms(ctx, instID)
	return
}

func (w *Web) page(c *fiber.Ctx, b base, banner []string, mode string, run store.Run) Page {
	pg := Page{Inst: b.inst, Banner: banner, Mode: mode, Profile: b.profile, Profiles: b.profiles, Run: run}
	if u, tok := w.session(c); u != nil {
		pg.User, pg.CSRF = u, csrfFor(tok)
		pg.CanEdit = canAccess(u, b.inst) && auth.Allows(u.Role, store.RoleEditor)
	}
	return pg
}

// ---- pages ----

func (w *Web) index(c *fiber.Ctx) error {
	all, err := w.Store.ListInstitutions(c.UserContext())
	if err != nil {
		return w.fail(c, err)
	}
	u, tok := w.session(c)
	if u == nil && w.RequireLogin {
		return c.Redirect("/login?next=" + url.QueryEscape(c.OriginalURL()))
	}
	pg := Page{}
	for _, in := range all { // private institutions are listed only to people who can open them
		if (in.PublicPages && !w.RequireLogin) || canAccess(u, in) {
			pg.Insts = append(pg.Insts, in)
		}
	}
	if u != nil {
		pg.User, pg.CSRF = u, csrfFor(tok)
	}
	return w.render(c, "index.html", pg)
}

func (w *Web) institution(c *fiber.Ctx) error {
	b, err := w.loadBase(c)
	if err != nil {
		return w.fail(c, err)
	}
	if done, err := w.gate(c, b.inst); done {
		return err
	}
	ctx := c.UserContext()
	l, err := w.loadLists(ctx, b.inst.ID)
	if err != nil {
		return w.fail(c, err)
	}
	runs, err := w.Store.ListRuns(ctx, b.inst.ID)
	if err != nil {
		return w.fail(c, err)
	}
	pg := w.page(c, b, nil, "home", store.Run{})
	pg.Groups, pg.Teach, pg.Rooms, pg.Runs = l.groups, l.teach, l.rooms, runs
	if run, _, err := service.PickRun(ctx, w.Store, b.inst, 0); err == nil {
		pg.Run = run
		pg.Downloads = append(pg.Downloads, downloads(b.inst, store.Run{}, b.profile, "groups", 0, "All classes")...)
		pg.Downloads = append(pg.Downloads, downloads(b.inst, store.Run{}, b.profile, "teachers", 0, "All teachers")...)
		pg.Downloads = append(pg.Downloads, downloads(b.inst, store.Run{}, b.profile, "rooms", 0, "All rooms")...)
	}
	return w.render(c, "institution.html", pg)
}

func (w *Web) entries(ctx context.Context, runID int64, f store.EntryFilter) ([]store.EntryView, error) {
	return w.Store.ListEntries(ctx, runID, f)
}

// /i/:id/view?type=all|group|teacher|room&id=N&profile=
func (w *Web) view(c *fiber.Ctx) error {
	b, err := w.loadBase(c)
	if err != nil {
		return w.fail(c, err)
	}
	if done, err := w.gate(c, b.inst); done {
		return err
	}
	ctx := c.UserContext()
	run, banner, err := w.pickRun(ctx, c, b.inst)
	if err != nil {
		return w.fail(c, err)
	}
	l, err := w.loadLists(ctx, b.inst.ID)
	if err != nil {
		return w.fail(c, err)
	}
	pg := w.page(c, b, banner, "view", run)
	typ, id := c.Query("type", "all"), int64(c.QueryInt("id", 0))
	add := func(title string, f store.EntryFilter) error {
		rows, err := w.entries(ctx, run.ID, f)
		if err != nil {
			return err
		}
		pg.Grids = append(pg.Grids, grid.Build(title, b.profile, b.inst, b.periods, rows, false))
		return nil
	}
	switch typ {
	case "all":
		for _, g := range l.groups {
			if err := add(g.Name, store.EntryFilter{GroupID: g.ID}); err != nil {
				return w.fail(c, err)
			}
		}
	case "group":
		for _, g := range l.groups {
			if g.ID == id {
				if err := add(g.Name, store.EntryFilter{GroupID: id}); err != nil {
					return w.fail(c, err)
				}
			}
		}
	case "teacher":
		for _, t := range l.teach {
			if t.ID == id {
				if err := add(t.Name, store.EntryFilter{TeacherID: id}); err != nil {
					return w.fail(c, err)
				}
			}
		}
	case "room":
		for _, r := range l.rooms {
			if r.ID == id {
				if err := add("Room "+r.Name, store.EntryFilter{RoomID: id}); err != nil {
					return w.fail(c, err)
				}
			}
		}
	default:
		return c.Status(400).SendString("type must be all, group, teacher or room")
	}
	if len(pg.Grids) == 0 {
		return c.Status(404).SendString("Nothing found for that selection.")
	}
	pg.Type, pg.TypeID = typ, id
	scope := map[string]string{"all": "groups", "group": "groups", "teacher": "teachers", "room": "rooms"}[typ]
	exportID := id
	if typ == "all" {
		exportID = 0
	}
	pg.Downloads = downloads(b.inst, run, b.profile, scope, exportID, "Download")
	return w.render(c, "timetable.html", pg)
}

// /i/:id/free?type=group|teacher|room&id=N : the same grid with free periods highlighted
func (w *Web) free(c *fiber.Ctx) error {
	b, err := w.loadBase(c)
	if err != nil {
		return w.fail(c, err)
	}
	if done, err := w.gate(c, b.inst); done {
		return err
	}
	ctx := c.UserContext()
	run, banner, err := w.pickRun(ctx, c, b.inst)
	if err != nil {
		return w.fail(c, err)
	}
	l, err := w.loadLists(ctx, b.inst.ID)
	if err != nil {
		return w.fail(c, err)
	}
	typ, id := c.Query("type"), int64(c.QueryInt("id", 0))
	var title string
	var f store.EntryFilter
	switch typ {
	case "group":
		f.GroupID = id
		for _, g := range l.groups {
			if g.ID == id {
				title = g.Name
			}
		}
	case "teacher":
		f.TeacherID = id
		for _, t := range l.teach {
			if t.ID == id {
				title = t.Name
			}
		}
	case "room":
		f.RoomID = id
		for _, r := range l.rooms {
			if r.ID == id {
				title = "Room " + r.Name
			}
		}
	}
	if title == "" {
		return c.Status(400).SendString("choose type=group|teacher|room and a valid id")
	}
	rows, err := w.entries(ctx, run.ID, f)
	if err != nil {
		return w.fail(c, err)
	}
	g := grid.Build(title+" — free periods in green", b.profile, b.inst, b.periods, rows, true)
	pg := w.page(c, b, banner, "free", run)
	pg.Grids = []grid.Grid{g}
	pg.Note = strconv.Itoa(g.Free) + " free period(s) per week"
	return w.render(c, "timetable.html", pg)
}

// /i/:id/check?teacher=&group=&room= : each one's week, plus when ALL chosen are free
func (w *Web) check(c *fiber.Ctx) error {
	b, err := w.loadBase(c)
	if err != nil {
		return w.fail(c, err)
	}
	if done, err := w.gate(c, b.inst); done {
		return err
	}
	ctx := c.UserContext()
	run, banner, err := w.pickRun(ctx, c, b.inst)
	if err != nil {
		return w.fail(c, err)
	}
	l, err := w.loadLists(ctx, b.inst.ID)
	if err != nil {
		return w.fail(c, err)
	}
	tid, gid, rid := int64(c.QueryInt("teacher", 0)), int64(c.QueryInt("group", 0)), int64(c.QueryInt("room", 0))
	if tid == 0 && gid == 0 && rid == 0 {
		return c.Status(400).SendString("choose at least one of teacher, group, room")
	}
	pg := w.page(c, b, banner, "check", run)
	var all [][]store.EntryView
	add := func(title string, f store.EntryFilter) error {
		rows, err := w.entries(ctx, run.ID, f)
		if err != nil {
			return err
		}
		all = append(all, rows)
		pg.Grids = append(pg.Grids, grid.Build(title, b.profile, b.inst, b.periods, rows, false))
		return nil
	}
	for _, t := range l.teach {
		if t.ID == tid {
			if err := add("Teacher: "+t.Name, store.EntryFilter{TeacherID: tid}); err != nil {
				return w.fail(c, err)
			}
		}
	}
	for _, g := range l.groups {
		if g.ID == gid {
			if err := add("Class: "+g.Name, store.EntryFilter{GroupID: gid}); err != nil {
				return w.fail(c, err)
			}
		}
	}
	for _, r := range l.rooms {
		if r.ID == rid {
			if err := add("Room: "+r.Name, store.EntryFilter{RoomID: rid}); err != nil {
				return w.fail(c, err)
			}
		}
	}
	if len(all) == 0 {
		return c.Status(404).SendString("Nothing found for that selection.")
	}
	both := grid.FreeTogether("Free at the same time (green = all of the above are free)", b.profile, b.inst, b.periods, all...)
	pg.Grids = append(pg.Grids, both)
	pg.Note = strconv.Itoa(both.Free) + " period(s) per week where everyone chosen is free"
	return w.render(c, "timetable.html", pg)
}

// /i/:id/runs/:runId : what happened in one generation (incl. what did not fit, and AI advice)
func (w *Web) runPage(c *fiber.Ctx) error {
	b, err := w.loadBase(c)
	if err != nil {
		return w.fail(c, err)
	}
	if done, err := w.gate(c, b.inst); done {
		return err
	}
	rid, err := strconv.ParseInt(c.Params("runId"), 10, 64)
	if err != nil {
		return w.fail(c, store.ErrNotFound)
	}
	run, err := w.Store.GetRun(c.UserContext(), rid)
	if err != nil || run.InstitutionID != b.inst.ID {
		return w.fail(c, store.ErrNotFound)
	}
	pg := w.page(c, b, nil, "run", run)
	_ = json.Unmarshal(run.Report, &pg.Report)
	if pg.Report.AI != nil && len(pg.Report.AI.Advice) > 0 {
		var a Advice
		if json.Unmarshal(pg.Report.AI.Advice, &a) == nil {
			pg.Advice = &a
		}
	}
	return w.render(c, "run.html", pg)
}
