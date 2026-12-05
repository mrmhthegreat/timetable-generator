package web

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

// POST /i/:id/runs/:runId/undo : put the run back as it was before the last hand edit
func (w *Web) doUndo(c *fiber.Ctx) error {
	b, run, user, token, done, err := w.editCtx(c)
	if done {
		return err
	}
	if !w.csrfOK(c, token) {
		return c.Status(403).SendString("This form has expired or did not come from this site. Go back, reload and try again.")
	}
	msg := "The last change was undone."
	if _, err := w.Gen.UndoEdit(c.UserContext(), run.ID, user.ID, user.Username); err != nil {
		var inv store.InvalidError
		if !errors.As(err, &inv) {
			return w.fail(c, err)
		}
		msg = inv.Error()
	}
	next := safeNext(c.FormValue("next"))
	if next == "/" {
		next = fmt.Sprintf("/i/%d/runs/%d/edit", b.inst.ID, run.ID)
	}
	return c.Redirect(next + sepFor(next) + "msg=" + url.QueryEscape(msg))
}

func sepFor(u string) string {
	for _, r := range u {
		if r == '?' {
			return "&"
		}
	}
	return "?"
}

// GET /i/:id/runs/:runId/substitutes?teacher=&day= : who could cover an absent teacher
func (w *Web) substitutesPage(c *fiber.Ctx) error {
	b, run, user, token, done, err := w.editCtx(c)
	if done {
		return err
	}
	ctx := c.UserContext()
	l, err := w.loadLists(ctx, b.inst.ID)
	if err != nil {
		return w.fail(c, err)
	}
	pg := w.page(c, b, []string{b.inst.Name + " — substitute teachers, run " + strconv.FormatInt(run.ID, 10)}, "view", run)
	pg.User, pg.CSRF, pg.Teach = user, csrfFor(token), l.teach
	for _, d := range b.inst.WorkingDays {
		pg.Days = append(pg.Days, time.Weekday(d%7).String())
	}
	pg.TypeID, pg.DayIdx = int64(c.QueryInt("teacher", 0)), c.QueryInt("day", 0)
	if pg.TypeID > 0 {
		pg.Searched = true
		if pg.Subs, err = w.Gen.Substitutes(ctx, run.ID, pg.TypeID, pg.DayIdx); err != nil {
			return w.fail(c, err)
		}
	}
	return w.render(c, "substitutes.html", pg)
}
