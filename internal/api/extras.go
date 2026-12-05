package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/mrmhthegreat/timetable-generator/internal/scheduler"
	"github.com/mrmhthegreat/timetable-generator/internal/service"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

func jsonUnmarshal(raw []byte, v any) error { return json.Unmarshal(raw, v) }

// ---- lessons ----

func (a *API) createLesson(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	var b struct {
		SubjectID         int64          `json:"subject_id"`
		TeacherID         int64          `json:"teacher_id"`
		GroupIDs          []int64        `json:"group_ids"`
		RoomKind          string         `json:"room_kind"`
		FixedRoomID       int64          `json:"fixed_room_id"`
		SessionsPerWeek   int            `json:"sessions_per_week"`
		PeriodsPerSession int            `json:"periods_per_session"`
		IsLab             bool           `json:"is_lab"`
		Retake            []store.Retake `json:"retake_groups"`
		Pins              []store.Pin    `json:"pins"`
	}
	if err := body(c, &b); err != nil {
		return fail(c, err)
	}
	ctx := c.UserContext()
	l, err := a.Store.CreateLesson(ctx, id, store.LessonInput{
		SubjectID: b.SubjectID, TeacherID: b.TeacherID, GroupIDs: b.GroupIDs, RoomKind: b.RoomKind, FixedRoomID: b.FixedRoomID,
		SessionsPerWeek: b.SessionsPerWeek, PeriodsPerSession: b.PeriodsPerSession, IsLab: b.IsLab, Retake: b.Retake,
	})
	if err != nil {
		return fail(c, err)
	}
	for _, p := range b.Pins {
		pin, err := a.Store.AddPin(ctx, id, l.ID, p)
		if err != nil {
			return fail(c, err)
		}
		l.Pins = append(l.Pins, pin)
	}
	return c.Status(201).JSON(l)
}

func (a *API) listLessons(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	out, err := a.Store.ListLessons(c.UserContext(), id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(out)
}

func (a *API) deleteLesson(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	rid, err := pathID(c, "rid")
	if err != nil {
		return fail(c, err)
	}
	if err := a.Store.Delete(c.UserContext(), id, "lesson", rid); err != nil {
		return fail(c, err)
	}
	return c.SendStatus(204)
}

func (a *API) addRetake(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	lid, err := pathID(c, "lid")
	if err != nil {
		return fail(c, err)
	}
	var r store.Retake
	if err := body(c, &r); err != nil {
		return fail(c, err)
	}
	if err := a.Store.AddRetake(c.UserContext(), id, lid, r); err != nil {
		return fail(c, err)
	}
	return c.SendStatus(204)
}

func (a *API) removeRetake(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	lid, err := pathID(c, "lid")
	if err != nil {
		return fail(c, err)
	}
	gid, err := pathID(c, "gid")
	if err != nil {
		return fail(c, err)
	}
	if err := a.Store.RemoveRetake(c.UserContext(), id, lid, gid); err != nil {
		return fail(c, err)
	}
	return c.SendStatus(204)
}

// POST .../lessons/:lid/pins {"day":0,"start":2,"room_id":5}: fix one session at an exact time.
func (a *API) addPin(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	lid, err := pathID(c, "lid")
	if err != nil {
		return fail(c, err)
	}
	var p store.Pin
	if err := body(c, &p); err != nil {
		return fail(c, err)
	}
	out, err := a.Store.AddPin(c.UserContext(), id, lid, p)
	if err != nil {
		return fail(c, err)
	}
	return c.Status(201).JSON(out)
}

func (a *API) deletePin(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	pid, err := pathID(c, "pid")
	if err != nil {
		return fail(c, err)
	}
	if err := a.Store.DeletePin(c.UserContext(), id, pid); err != nil {
		return fail(c, err)
	}
	return c.SendStatus(204)
}

// ---- CSV import ----

func (a *API) csvSource(c *fiber.Ctx) (io.Reader, error) {
	if fh, err := c.FormFile("file"); err == nil {
		f, err := fh.Open()
		if err != nil {
			return nil, badRequest("cannot read the uploaded file")
		}
		return f, nil // closed when the request ends (multipart temp file)
	}
	if len(c.Body()) > 0 {
		return strings.NewReader(string(c.Body())), nil
	}
	return nil, badRequest(`upload the CSV as multipart field "file", or send it as the request body`)
}

// mapping reads ?map=field:Header (repeatable).
func mapping(c *fiber.Ctx) map[string]string {
	out := map[string]string{}
	for _, raw := range c.Context().QueryArgs().PeekMulti("map") {
		if i := strings.Index(string(raw), ":"); i > 0 {
			out[strings.TrimSpace(string(raw[:i]))] = strings.TrimSpace(string(raw[i+1:]))
		}
	}
	return out
}

func (a *API) mapper(c *fiber.Ctx) service.ColumnMapper {
	if c.QueryBool("use_ai", false) && a.AI != nil {
		return a.AI
	}
	return nil
}

// POST /institutions/:id/import/csv?period_minutes=90&department=&dry_run=true&use_ai=true&map=code:Paper
func (a *API) importCSV(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	src, err := a.csvSource(c)
	if err != nil {
		return fail(c, err)
	}
	if cl, ok := src.(io.Closer); ok {
		defer cl.Close()
	}
	ctx, cancel := context.WithTimeout(c.UserContext(), 2*time.Minute)
	defer cancel()
	res, err := service.ImportCSV(ctx, a.Store, id, src, service.ImportOptions{
		PeriodMinutes:    c.QueryInt("period_minutes", 0),
		CreditMinutes:    c.QueryInt("credit_minutes", 0),
		LabCreditMinutes: c.QueryInt("lab_credit_minutes", 0),
		Department:       c.Query("department"),
		DryRun:           c.QueryBool("dry_run", false),
		Mapping:          mapping(c),
		Mapper:           a.mapper(c),
	})
	if err != nil {
		return fail(c, err)
	}
	if !res.DryRun {
		a.audit(c, id, "import.csv", fmt.Sprintf("%d lessons created, %d already existed", res.LessonsCreated, res.LessonsExisting))
	}
	return c.JSON(res)
}

// POST /institutions/:id/import/csv/columns : which column would be used for what? (saves nothing)
func (a *API) csvColumns(c *fiber.Ctx) error {
	src, err := a.csvSource(c)
	if err != nil {
		return fail(c, err)
	}
	if cl, ok := src.(io.Closer); ok {
		defer cl.Close()
	}
	ctx, cancel := context.WithTimeout(c.UserContext(), 2*time.Minute)
	defer cancel()
	cols, missing, err := service.Suggest(ctx, src, a.mapper(c))
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(fiber.Map{"columns": cols, "missing": missing, "fields": service.Fields()})
}

// ---- generate ----

func (a *API) precheck(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	prob, err := a.Gen.LoadProblem(c.UserContext(), id)
	if err != nil {
		return fail(c, err)
	}
	issues := scheduler.Precheck(prob)
	if issues == nil {
		issues = []scheduler.Issue{}
	}
	return c.JSON(fiber.Map{"ok": !scheduler.HasErrors(issues), "issues": issues})
}

func (a *API) generate(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	var req service.Request
	if err := optBody(c, &req); err != nil {
		return fail(c, err)
	}
	if req.TimeoutSeconds < 0 || req.TimeoutSeconds > 600 {
		return fail(c, badRequest("timeout_seconds must be 0-600"))
	}
	run, err := a.Gen.Start(c.UserContext(), id, req)
	if err != nil {
		return fail(c, err)
	}
	a.audit(c, id, "run.generate", fmt.Sprintf("run %d", run.ID))
	return c.Status(202).JSON(run) // poll GET .../runs/:runId
}

func (a *API) listRuns(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	out, err := a.Store.ListRuns(c.UserContext(), id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(out)
}

func (a *API) ownedRun(c *fiber.Ctx) (store.Run, error) {
	id, err := pathID(c, "id")
	if err != nil {
		return store.Run{}, err
	}
	rid, err := pathID(c, "runId")
	if err != nil {
		return store.Run{}, err
	}
	run, err := a.Store.GetRun(c.UserContext(), rid)
	if err != nil {
		return run, err
	}
	if run.InstitutionID != id {
		return run, store.ErrNotFound // do not reveal that it exists elsewhere
	}
	return run, nil
}

func (a *API) getRun(c *fiber.Ctx) error {
	run, err := a.ownedRun(c)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(run)
}

// ?teacher_id= &room_id= &group_id=
func (a *API) listEntries(c *fiber.Ctx) error {
	run, err := a.ownedRun(c)
	if err != nil {
		return fail(c, err)
	}
	out, err := a.Store.ListEntries(c.UserContext(), run.ID, store.EntryFilter{
		TeacherID: int64(c.QueryInt("teacher_id", 0)), RoomID: int64(c.QueryInt("room_id", 0)), GroupID: int64(c.QueryInt("group_id", 0)),
	})
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(out)
}

// GET .../runs/:runId/validate : re-check a stored timetable against every rule today.
func (a *API) validateRun(c *fiber.Ctx) error {
	run, err := a.ownedRun(c)
	if err != nil {
		return fail(c, err)
	}
	ctx := c.UserContext()
	prob, err := a.Gen.LoadProblem(ctx, run.InstitutionID)
	if err != nil {
		return fail(c, err)
	}
	es, err := a.Store.ListEntries(ctx, run.ID, store.EntryFilter{})
	if err != nil {
		return fail(c, err)
	}
	pl := service.EntriesToPlacements(es)
	problems, exceptions, missing := []string{}, []string{}, scheduler.Missing(prob, pl)
	for _, v := range scheduler.CheckDetailed(prob, pl) {
		if v.Kind == scheduler.KindClash {
			problems = append(problems, v.Message)
		} else {
			exceptions = append(exceptions, v.Message) // an institution rule that was knowingly bent by hand
		}
	}
	if missing == nil {
		missing = []string{}
	}
	if inst, err := a.Store.GetInstitution(ctx, run.InstitutionID); err == nil {
		problems = service.Humanize(prob, inst.WorkingDays, problems)
		exceptions = service.Humanize(prob, inst.WorkingDays, exceptions)
	}
	// valid = nothing physically impossible. rule_exceptions are policy rules bent on purpose (force=true edits).
	return c.JSON(fiber.Map{"valid": len(problems) == 0, "complete": len(missing) == 0, "problems": problems, "rule_exceptions": exceptions, "missing": missing})
}

// ---- approval ----

func (a *API) approveRun(c *fiber.Ctx) error {
	run, err := a.ownedRun(c)
	if err != nil {
		return fail(c, err)
	}
	if run.Status != "done" {
		return fail(c, badRequest(`only a complete run (status "done") can be approved; this one is "`+run.Status+`"`))
	}
	var b struct {
		ApprovedBy    string `json:"approved_by"`
		EffectiveFrom string `json:"effective_from"`
		Force         bool   `json:"force"`
	}
	if err := optBody(c, &b); err != nil {
		return fail(c, err)
	}
	if conflicts, err := a.Gen.ApprovalConflicts(c.UserContext(), run); err != nil {
		return fail(c, err)
	} else if len(conflicts) > 0 && !b.Force {
		return c.Status(422).JSON(fiber.Map{
			"error":     "approving this timetable would double-book teachers who also teach in another institution: regenerate this run (it now avoids those times), or send {\"force\": true} to approve anyway",
			"conflicts": conflicts, "can_force": true})
	}
	if b.ApprovedBy == "" {
		b.ApprovedBy = a.who(c).Username
	}
	out, err := a.Store.UpsertApproval(c.UserContext(), store.Approval{
		InstitutionID: run.InstitutionID, RunID: run.ID, ApprovedBy: b.ApprovedBy, EffectiveFrom: b.EffectiveFrom})
	if err != nil {
		return fail(c, err)
	}
	a.audit(c, run.InstitutionID, "run.approve", fmt.Sprintf("run %d by %s", run.ID, b.ApprovedBy))
	return c.JSON(out)
}

func (a *API) getApproval(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	out, err := a.Store.GetApproval(c.UserContext(), id)
	if err == store.ErrNotFound {
		return c.JSON(fiber.Map{"approved": false})
	}
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(fiber.Map{"approved": true, "approval": out})
}

func (a *API) revokeApproval(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	if err := a.Store.DeleteApproval(c.UserContext(), id); err != nil {
		return fail(c, err)
	}
	a.audit(c, id, "approval.revoke", "")
	return c.SendStatus(204)
}

// ---- AI ----

func (a *API) aiStatus(c *fiber.Ctx) error {
	if a.AI == nil {
		return c.JSON(fiber.Map{"configured": false, "how": "set AI_PROVIDER=ollama (and optionally OLLAMA_URL, OLLAMA_MODEL), then restart"})
	}
	ctx, cancel := context.WithTimeout(c.UserContext(), 5*time.Second)
	defer cancel()
	return c.JSON(fiber.Map{"configured": true, "ollama": a.AI.Status(ctx)})
}
