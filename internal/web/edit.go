package web

import (
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"

	"github.com/gofiber/fiber/v2"

	"github.com/mrmhthegreat/timetable-generator/internal/grid"
	"github.com/mrmhthegreat/timetable-generator/internal/service"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

// AltView is one place a session could go, with readable period names.
type AltView struct {
	service.Alt
	Label string
	Time  string
}

type DayOptions struct {
	Name    string
	Options []AltView
}

func (w *Web) altViews(alts []service.Alt, periods []store.Period, profile string) []DayOptions {
	heads := grid.Heads(profile, periods)
	sort.SliceStable(alts, func(i, j int) bool {
		if alts[i].Day != alts[j].Day {
			return alts[i].Day < alts[j].Day
		}
		return alts[i].Start < alts[j].Start
	})
	var out []DayOptions
	for _, a := range alts {
		v := AltView{Alt: a}
		if a.Start < len(heads) {
			v.Label, v.Time = heads[a.Start].Label, heads[a.Start].Time
		}
		if len(out) == 0 || out[len(out)-1].Name != a.DayName {
			out = append(out, DayOptions{Name: a.DayName})
		}
		out[len(out)-1].Options = append(out[len(out)-1].Options, v)
	}
	return out
}

// editCtx loads what every editing page needs and checks the person may edit.
func (w *Web) editCtx(c *fiber.Ctx) (b base, run store.Run, user *store.User, token string, done bool, err error) {
	if b, err = w.loadBase(c); err != nil {
		return b, run, nil, "", true, w.fail(c, err)
	}
	if user, token, done, err = w.editor(c, b.inst); done {
		return b, run, nil, "", true, err
	}
	rid, perr := strconv.ParseInt(c.Params("runId"), 10, 64)
	if perr != nil {
		return b, run, nil, "", true, w.fail(c, store.ErrNotFound)
	}
	if run, err = w.Store.GetRun(c.UserContext(), rid); err != nil || run.InstitutionID != b.inst.ID {
		return b, run, nil, "", true, w.fail(c, store.ErrNotFound)
	}
	return b, run, user, token, false, nil
}

func (w *Web) locked(c *fiber.Ctx, run store.Run) bool {
	a, err := w.Store.GetApproval(c.UserContext(), run.InstitutionID)
	return err == nil && a.RunID == run.ID
}

// GET /i/:id/runs/:runId/edit?type=all|group|teacher|room&id=
func (w *Web) editPage(c *fiber.Ctx) error {
	b, run, user, token, done, err := w.editCtx(c)
	if done {
		return err
	}
	ctx := c.UserContext()
	l, err := w.loadLists(ctx, b.inst.ID)
	if err != nil {
		return w.fail(c, err)
	}
	pg := w.page(c, b, []string{b.inst.Name + " — editing run " + itoa(run.ID)}, "edit", run)
	pg.User, pg.CSRF = user, csrfFor(token)
	pg.Locked = w.locked(c, run)
	pg.Edit = !pg.Locked && (run.Status == "done" || run.Status == "partial")
	pg.Notice = c.Query("msg")
	pg.Undo = w.Store.CountSnapshots(ctx, run.ID)
	pg.Next = c.OriginalURL()
	typ, id := c.Query("type", "all"), int64(c.QueryInt("id", 0))
	add := func(title string, f store.EntryFilter) error {
		rows, err := w.Store.ListEntries(ctx, run.ID, f)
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
				err = add(g.Name, store.EntryFilter{GroupID: id})
			}
		}
	case "teacher":
		for _, t := range l.teach {
			if t.ID == id {
				err = add(t.Name, store.EntryFilter{TeacherID: id})
			}
		}
	case "room":
		for _, r := range l.rooms {
			if r.ID == id {
				err = add("Room "+r.Name, store.EntryFilter{RoomID: id})
			}
		}
	}
	if err != nil {
		return w.fail(c, err)
	}
	pg.Groups, pg.Teach, pg.Rooms = l.groups, l.teach, l.rooms
	if pg.Missing, err = w.Gen.Unplaced(ctx, run.ID); err != nil {
		return w.fail(c, err)
	}
	return w.render(c, "timetable.html", pg)
}

func csrfFor(token string) string { return csrfToken(token) }

// entry finds one session of a run, described with names.
func (w *Web) entry(c *fiber.Ctx, runID int64, eid int64) (store.EntryView, bool) {
	all, err := w.Store.ListEntries(c.UserContext(), runID, store.EntryFilter{})
	if err != nil {
		return store.EntryView{}, false
	}
	for _, e := range all {
		if e.ID == eid {
			return e, true
		}
	}
	return store.EntryView{}, false
}

func (w *Web) back(c *fiber.Ctx, runID int64, inst store.Institution, msg string) error {
	next := safeNext(c.FormValue("next"))
	if next == "/" {
		next = fmt.Sprintf("/i/%d/runs/%d/edit", inst.ID, runID)
	}
	u, err := url.Parse(next)
	if err != nil {
		return c.Redirect(fmt.Sprintf("/i/%d/runs/%d/edit", inst.ID, runID))
	}
	q := u.Query()
	q.Set("msg", msg)
	u.RawQuery = q.Encode()
	return c.Redirect(u.String())
}

// GET .../entries/:eid/move : where can this session go?
func (w *Web) movePage(c *fiber.Ctx) error {
	b, run, user, token, done, err := w.editCtx(c)
	if done {
		return err
	}
	eid, _ := strconv.ParseInt(c.Params("eid"), 10, 64)
	e, ok := w.entry(c, run.ID, eid)
	if !ok {
		return w.fail(c, store.ErrNotFound)
	}
	pg := w.page(c, b, []string{b.inst.Name + " — move a session"}, "move", run)
	pg.User, pg.CSRF = user, csrfFor(token)
	pg.Next = c.Query("next")
	pg.Entry = &e
	pg.Locked = w.locked(c, run)
	if !pg.Locked {
		alts, err := w.Gen.Alternatives(c.UserContext(), run.ID, eid)
		if err != nil {
			return w.fail(c, err)
		}
		pg.Options = w.altViews(alts, b.periods, b.profile)
	}
	return w.render(c, "move.html", pg)
}

func (w *Web) intForm(c *fiber.Ctx, name string) (int, bool) {
	n, err := strconv.Atoi(c.FormValue(name))
	return n, err == nil
}

// apply runs one edit and either redirects back (success) or re-shows the page with the reasons.
func (w *Web) apply(c *fiber.Ctx, b base, run store.Run, user *store.User, token string, op service.EditOp, mode string, entry *store.EntryView, success string) error {
	req := service.EditRequest{Edits: []service.EditOp{op}, Force: c.FormValue("force") == "1"}
	_, err := w.Gen.EditRun(c.UserContext(), run.ID, req, user.ID, user.Username)
	if err == nil {
		return w.back(c, run.ID, b.inst, success)
	}
	pg := w.page(c, b, []string{b.inst.Name + " — edit not applied"}, mode, run)
	pg.User, pg.CSRF = user, csrfFor(token)
	pg.Next, pg.Entry, pg.Pending = c.FormValue("next"), entry, &op
	var rej *service.EditRejected
	var lk service.LockedError
	switch {
	case errors.As(err, &rej):
		pg.CanForce = rej.CanForce
		for _, v := range rej.Violations {
			pg.Errors = append(pg.Errors, v.Message)
		}
		c.Status(422)
	case errors.As(err, &lk):
		pg.Locked = true
		c.Status(409)
	default:
		var inv store.InvalidError
		if errors.As(err, &inv) {
			pg.Errors = []string{inv.Msg}
			c.Status(400)
		} else {
			return w.fail(c, err)
		}
	}
	return w.render(c, "move.html", pg)
}

// POST .../entries/:eid/move
func (w *Web) doMove(c *fiber.Ctx) error {
	b, run, user, token, done, err := w.editCtx(c)
	if done {
		return err
	}
	if !w.csrfOK(c, token) {
		return c.Status(403).SendString("This form has expired or did not come from this site. Go back, reload and try again.")
	}
	eid, _ := strconv.ParseInt(c.Params("eid"), 10, 64)
	e, ok := w.entry(c, run.ID, eid)
	if !ok {
		return w.fail(c, store.ErrNotFound)
	}
	day, ok1 := w.intForm(c, "day")
	start, ok2 := w.intForm(c, "start")
	if !ok1 || !ok2 {
		return c.Status(400).SendString("day and start are required")
	}
	room, _ := w.intForm(c, "room")
	op := service.EditOp{Op: "move", EntryID: eid, Day: &day, Start: &start, RoomID: int64(room)}
	return w.apply(c, b, run, user, token, op, "move", &e, "Session moved.")
}

// POST .../entries/:eid/remove
func (w *Web) doRemove(c *fiber.Ctx) error {
	b, run, user, token, done, err := w.editCtx(c)
	if done {
		return err
	}
	if !w.csrfOK(c, token) {
		return c.Status(403).SendString("This form has expired or did not come from this site. Go back, reload and try again.")
	}
	eid, _ := strconv.ParseInt(c.Params("eid"), 10, 64)
	e, ok := w.entry(c, run.ID, eid)
	if !ok {
		return w.fail(c, store.ErrNotFound)
	}
	return w.apply(c, b, run, user, token, service.EditOp{Op: "delete", EntryID: eid}, "move", &e, "Session removed. It now shows under “still to place”.")
}

// GET .../lessons/:lid/place : where could one more session of this lesson go?
func (w *Web) placePage(c *fiber.Ctx) error {
	b, run, user, token, done, err := w.editCtx(c)
	if done {
		return err
	}
	lid, _ := strconv.ParseInt(c.Params("lid"), 10, 64)
	missing, err := w.Gen.Unplaced(c.UserContext(), run.ID)
	if err != nil {
		return w.fail(c, err)
	}
	var m *service.MissingSession
	for i := range missing {
		if missing[i].LessonID == lid {
			m = &missing[i]
		}
	}
	pg := w.page(c, b, []string{b.inst.Name + " — place a session"}, "place", run)
	pg.User, pg.CSRF = user, csrfFor(token)
	pg.Next = c.Query("next")
	pg.Locked = w.locked(c, run)
	pg.Lesson = m
	if m != nil && !pg.Locked {
		alts, err := w.Gen.AddOptions(c.UserContext(), run.ID, lid)
		if err != nil {
			return w.fail(c, err)
		}
		pg.Options = w.altViews(alts, b.periods, b.profile)
	}
	return w.render(c, "move.html", pg)
}

// POST .../lessons/:lid/place
func (w *Web) doPlace(c *fiber.Ctx) error {
	b, run, user, token, done, err := w.editCtx(c)
	if done {
		return err
	}
	if !w.csrfOK(c, token) {
		return c.Status(403).SendString("This form has expired or did not come from this site. Go back, reload and try again.")
	}
	lid, _ := strconv.ParseInt(c.Params("lid"), 10, 64)
	day, ok1 := w.intForm(c, "day")
	start, ok2 := w.intForm(c, "start")
	if !ok1 || !ok2 {
		return c.Status(400).SendString("day and start are required")
	}
	room, _ := w.intForm(c, "room")
	op := service.EditOp{Op: "add", LessonID: lid, Day: &day, Start: &start, RoomID: int64(room)}
	return w.apply(c, b, run, user, token, op, "place", nil, "Session placed.")
}

// POST .../copy : make an editable copy of a (possibly approved) run
func (w *Web) doCopy(c *fiber.Ctx) error {
	b, run, user, token, done, err := w.editCtx(c)
	if done {
		return err
	}
	if !w.csrfOK(c, token) {
		return c.Status(403).SendString("This form has expired or did not come from this site. Go back, reload and try again.")
	}
	cp, err := w.Gen.CopyRun(c.UserContext(), run.ID, user.ID, user.Username)
	if err != nil {
		return w.fail(c, err)
	}
	return c.Redirect(fmt.Sprintf("/i/%d/runs/%d/edit?msg=%s", b.inst.ID, cp.ID, url.QueryEscape("This is an editable copy. The original is unchanged.")))
}
