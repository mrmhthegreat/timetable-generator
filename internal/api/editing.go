package api

import (
	"bytes"
	"fmt"
	"strconv"

	"github.com/gofiber/fiber/v2"

	"github.com/mrmhthegreat/timetable-generator/internal/service"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

// POST .../runs/:runId/copy : an editable duplicate (the original, even if approved, is untouched)
func (a *API) copyRun(c *fiber.Ctx) error {
	run, err := a.ownedRun(c)
	if err != nil {
		return fail(c, err)
	}
	p := a.who(c)
	cp, err := a.Gen.CopyRun(c.UserContext(), run.ID, p.UserID, p.actor())
	if err != nil {
		return fail(c, err)
	}
	return c.Status(201).JSON(cp)
}

// POST .../runs/:runId/edits {"edits":[{"op":"move","entry_id":5,"day":2,"start":1}], "force":false}
func (a *API) editRun(c *fiber.Ctx) error {
	run, err := a.ownedRun(c)
	if err != nil {
		return fail(c, err)
	}
	var req service.EditRequest
	if err := body(c, &req); err != nil {
		return fail(c, err)
	}
	p := a.who(c)
	res, err := a.Gen.EditRun(c.UserContext(), run.ID, req, p.UserID, p.actor())
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(res)
}

func (a *API) unplaced(c *fiber.Ctx) error {
	run, err := a.ownedRun(c)
	if err != nil {
		return fail(c, err)
	}
	out, err := a.Gen.Unplaced(c.UserContext(), run.ID)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(out)
}

// GET .../entries/:entryId/alternatives : every place this session could move to
func (a *API) alternatives(c *fiber.Ctx) error {
	run, err := a.ownedRun(c)
	if err != nil {
		return fail(c, err)
	}
	eid, err := pathID(c, "entryId")
	if err != nil {
		return fail(c, err)
	}
	out, err := a.Gen.Alternatives(c.UserContext(), run.ID, eid)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(out)
}

// GET .../lessons/:lessonId/options : where one more session of a lesson could go
func (a *API) addOptions(c *fiber.Ctx) error {
	run, err := a.ownedRun(c)
	if err != nil {
		return fail(c, err)
	}
	lid, err := pathID(c, "lessonId")
	if err != nil {
		return fail(c, err)
	}
	out, err := a.Gen.AddOptions(c.UserContext(), run.ID, lid)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(out)
}

// GET /institutions/:id/export?format=pdf|xlsx&scope=groups|teachers|rooms&id=&run=&profile=
func (a *API) exportFile(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	var buf bytes.Buffer
	info, err := service.Export(c.UserContext(), a.Store, id, service.ExportRequest{
		RunID:   int64(c.QueryInt("run", 0)),
		Profile: c.Query("profile"),
		Scope:   c.Query("scope"),
		ID:      int64(c.QueryInt("id", 0)),
		Format:  c.Query("format", "pdf"),
	}, &buf)
	if err != nil {
		return fail(c, err)
	}
	c.Set("Content-Type", info.ContentType)
	c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, info.Filename))
	c.Set("Content-Length", strconv.Itoa(buf.Len()))
	return c.Send(buf.Bytes())
}

var _ = store.ErrNotFound
