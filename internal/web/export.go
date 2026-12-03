package web

import (
	"bytes"
	"fmt"
	"net/url"
	"strconv"

	"github.com/gofiber/fiber/v2"

	"github.com/mrmhthegreat/timetable-generator/internal/service"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

// exportLink builds a download address for the current page's institution.
func exportLink(inst store.Institution, run store.Run, profile, format, scope string, id int64) string {
	q := url.Values{}
	q.Set("format", format)
	q.Set("scope", scope)
	if id > 0 {
		q.Set("id", itoa(id))
	}
	if run.ID > 0 {
		q.Set("run", itoa(run.ID))
	}
	if profile != "" {
		q.Set("profile", profile)
	}
	return fmt.Sprintf("/i/%d/export?%s", inst.ID, q.Encode())
}

func downloads(inst store.Institution, run store.Run, profile, scope string, id int64, label string) []Link {
	return []Link{
		{Label: label + " (PDF)", URL: exportLink(inst, run, profile, "pdf", scope, id)},
		{Label: label + " (Excel)", URL: exportLink(inst, run, profile, "xlsx", scope, id)},
	}
}

// GET /i/:id/export?format=pdf|xlsx&scope=groups|teachers|rooms&id=&run=&profile=
func (w *Web) export(c *fiber.Ctx) error {
	b, err := w.loadBase(c)
	if err != nil {
		return w.fail(c, err)
	}
	if done, err := w.gate(c, b.inst); done {
		return err
	}
	var buf bytes.Buffer
	info, err := service.Export(c.UserContext(), w.Store, b.inst.ID, service.ExportRequest{
		RunID: int64(c.QueryInt("run", 0)), Profile: b.profile, Scope: c.Query("scope"),
		ID: int64(c.QueryInt("id", 0)), Format: c.Query("format", "pdf"),
	}, &buf)
	if err != nil {
		if _, ok := err.(store.InvalidError); ok {
			return c.Status(400).SendString(err.Error())
		}
		return w.fail(c, err)
	}
	c.Set("Content-Type", info.ContentType)
	c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, info.Filename))
	c.Set("Content-Length", strconv.Itoa(buf.Len()))
	return c.Send(buf.Bytes())
}
