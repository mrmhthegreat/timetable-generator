package api

import (
	"github.com/gofiber/fiber/v2"

	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

// POST .../runs/:runId/undo : put the run back as it was before the last hand edit
func (a *API) undoRun(c *fiber.Ctx) error {
	run, err := a.ownedRun(c)
	if err != nil {
		return fail(c, err)
	}
	p := a.who(c)
	out, err := a.Gen.UndoEdit(c.UserContext(), run.ID, p.UserID, p.actor())
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(out)
}

// GET .../runs/:runId/substitutes?teacher=ID&day=N : who could cover an absent teacher
func (a *API) substitutes(c *fiber.Ctx) error {
	run, err := a.ownedRun(c)
	if err != nil {
		return fail(c, err)
	}
	tid := int64(c.QueryInt("teacher", 0))
	if tid <= 0 {
		return fail(c, badRequest("teacher=<teacher id> is required"))
	}
	ts, err := a.Store.ListTeachers(c.UserContext(), run.InstitutionID)
	if err != nil {
		return fail(c, err)
	}
	found := false
	for _, t := range ts {
		found = found || t.ID == tid
	}
	if !found {
		return fail(c, store.ErrNotFound)
	}
	out, err := a.Gen.Substitutes(c.UserContext(), run.ID, tid, c.QueryInt("day", 0))
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(out)
}

// GET /people : teacher records that are linked across institutions (same person_key), grouped
func (a *API) people(c *fiber.Ctx) error {
	links, err := a.Store.ListPeople(c.UserContext())
	if err != nil {
		return fail(c, err)
	}
	type person struct {
		PersonKey string `json:"person_key"`
		Records   []any  `json:"records"`
	}
	var out []person
	for _, l := range links {
		if len(out) == 0 || out[len(out)-1].PersonKey != l.PersonKey {
			out = append(out, person{PersonKey: l.PersonKey})
		}
		out[len(out)-1].Records = append(out[len(out)-1].Records, l)
	}
	if out == nil {
		out = []person{}
	}
	return c.JSON(out)
}
