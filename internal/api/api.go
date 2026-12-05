// Package api is the Fiber HTTP layer. Handlers stay thin: parse, call the
// store / service, answer in JSON.
package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/mrmhthegreat/timetable-generator/internal/ai"
	"github.com/mrmhthegreat/timetable-generator/internal/auth"
	"github.com/mrmhthegreat/timetable-generator/internal/service"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

type API struct {
	Store *store.Store
	Gen   *service.Generator
	AI    *ai.Ollama // nil = AI not configured
	// AdminKey protects the API. Empty = open (fine on your own computer, not on the internet).
	// With a key set: the admin key can do everything; each institution also gets its own key
	// that works only for that institution (multi-tenant).
	AdminKey string
	// SessionTTL is how long a login lasts (default 12 hours).
	SessionTTL time.Duration

	// Throttle limits wrong passwords. Share one with the web pages (server.New does).
	Throttle *auth.Throttle

	// AdminOK says whether this request may use administrator powers (IP/country/city lock). nil = always.
	AdminOK func(*fiber.Ctx) bool
}

func (a *API) adminOK(c *fiber.Ctx) bool { return a.AdminOK == nil || a.AdminOK(c) }

func adminBlocked(c *fiber.Ctx) error {
	return c.Status(403).JSON(fiber.Map{"error": "administrator access is not allowed from this network or location"})
}

// ---- errors ----

type badRequest string

func (e badRequest) Error() string { return string(e) }

func fail(c *fiber.Ctx, err error) error {
	var br badRequest
	var inv store.InvalidError
	var pre *service.PrecheckError
	var imp *service.ImportError
	var mc *service.MissingColumnsError
	var rej *service.EditRejected
	var locked service.LockedError
	var frozen service.FrozenError
	switch {
	case errors.As(err, &rej):
		return c.Status(422).JSON(fiber.Map{"error": rej.Error(), "violations": rej.Violations, "can_force": rej.CanForce})
	case errors.As(err, &frozen):
		return c.Status(423).JSON(fiber.Map{"error": frozen.Error()})
	case errors.As(err, &locked):
		return c.Status(409).JSON(fiber.Map{"error": locked.Error()})
	case errors.Is(err, auth.ErrPassword):
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	case errors.As(err, &pre):
		return c.Status(422).JSON(fiber.Map{"error": pre.Error(), "issues": pre.Issues, "hint": `fix these, or send {"force": true} to generate anyway`})
	case errors.As(err, &imp):
		return c.Status(422).JSON(fiber.Map{"error": imp.Error(), "result": imp.Result})
	case errors.As(err, &mc):
		return c.Status(422).JSON(fiber.Map{"error": mc.Error(), "missing": mc.Missing, "headers": mc.Headers, "detected": mc.Detected, "fields": mc.Fields,
			"hint": "add ?map=field:Header (repeat for each), or ?use_ai=true if an AI is configured"})
	case errors.As(err, &br):
		return c.Status(400).JSON(fiber.Map{"error": br.Error()})
	case errors.As(err, &inv):
		return c.Status(400).JSON(fiber.Map{"error": inv.Error()})
	case errors.Is(err, store.ErrNotFound):
		return c.Status(404).JSON(fiber.Map{"error": "not found (or it belongs to another institution)"})
	case errors.Is(err, store.ErrConflict):
		return c.Status(409).JSON(fiber.Map{"error": "that already exists"})
	}
	log.Printf("internal error: %v", err)
	return c.Status(500).JSON(fiber.Map{"error": "internal error"})
}

func pathID(c *fiber.Ctx, name string) (int64, error) {
	id, err := strconv.ParseInt(c.Params(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, badRequest("invalid id in the path: " + name)
	}
	return id, nil
}

// body decodes the JSON request body (whatever the Content-Type header says).
func body(c *fiber.Ctx, v any) error {
	if len(c.Body()) == 0 {
		return badRequest("a JSON body is required")
	}
	if err := json.Unmarshal(c.Body(), v); err != nil {
		return badRequest("invalid JSON: " + err.Error())
	}
	return nil
}

// optBody is like body but an empty body is fine.
func optBody(c *fiber.Ctx, v any) error {
	if len(c.Body()) == 0 {
		return nil
	}
	return body(c, v)
}

func newKey() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return "tt_" + hex.EncodeToString(b)
}

// Register mounts every route under r (normally /api).
func (a *API) Register(r fiber.Router) {
	if a.SessionTTL <= 0 {
		a.SessionTTL = 12 * time.Hour
	}
	if a.Throttle == nil {
		a.Throttle = auth.NewThrottle()
	}

	r.Post("/auth/login", a.login) // the only route that needs no credentials
	r.Use(a.auth)
	g, admin := a.guard, a.adminOnly

	r.Post("/auth/logout", a.logout)
	r.Get("/auth/me", a.me)
	r.Post("/auth/password", a.changePassword)

	r.Get("/presets", func(c *fiber.Ctx) error { return c.JSON(service.PresetList()) })
	r.Get("/import/fields", func(c *fiber.Ctx) error { return c.JSON(service.Fields()) })
	r.Get("/ai/status", a.aiStatus)

	// installation-wide administration
	r.Get("/users", admin, a.listAllUsers)
	r.Post("/users", admin, a.createAnyUser)
	r.Patch("/users/:uid", admin, a.updateAnyUser)
	r.Delete("/users/:uid", admin, a.deleteAnyUser)

	r.Get("/people", admin, a.people)
	r.Post("/institutions", admin, a.createInstitution)
	r.Get("/institutions", a.listInstitutions)
	r.Get("/institutions/:id", g, a.getInstitution)
	r.Put("/institutions/:id", g, a.updateInstitution)
	r.Patch("/institutions/:id", g, a.updateInstitution)
	r.Post("/institutions/:id/rotate-key", g, a.rotateKey)

	r.Get("/institutions/:id/users", g, a.listUsers)
	r.Post("/institutions/:id/users", g, a.createUser)
	r.Patch("/institutions/:id/users/:uid", g, a.updateUser)
	r.Delete("/institutions/:id/users/:uid", g, a.deleteUser)
	r.Get("/institutions/:id/audit", g, a.listAudit)

	r.Put("/institutions/:id/periods", g, a.setPeriods)
	r.Get("/institutions/:id/periods", g, a.listPeriods)

	a.resource(r, "rooms", "room", roomOps)
	a.resource(r, "teachers", "teacher", teacherOps)
	a.resource(r, "groups", "group", groupOps)
	a.resource(r, "subjects", "subject", subjectOps)

	r.Put("/institutions/:id/unavailable/:kind/:rid", g, a.setUnavailable)
	r.Get("/institutions/:id/unavailable", g, a.listUnavailable)

	r.Post("/institutions/:id/lessons", g, a.createLesson)
	r.Get("/institutions/:id/lessons", g, a.listLessons)
	r.Delete("/institutions/:id/lessons/:rid", g, a.deleteLesson)
	r.Post("/institutions/:id/lessons/:lid/retake", g, a.addRetake)
	r.Delete("/institutions/:id/lessons/:lid/retake/:gid", g, a.removeRetake)
	r.Post("/institutions/:id/lessons/:lid/pins", g, a.addPin)
	r.Delete("/institutions/:id/pins/:pid", g, a.deletePin)

	r.Post("/institutions/:id/import/csv", g, a.importCSV)
	r.Post("/institutions/:id/import/csv/columns", g, a.csvColumns)

	r.Post("/institutions/:id/precheck", g, a.precheck)
	r.Post("/institutions/:id/generate", g, a.generate)
	r.Get("/institutions/:id/runs", g, a.listRuns)
	r.Get("/institutions/:id/runs/:runId", g, a.getRun)
	r.Get("/institutions/:id/runs/:runId/entries", g, a.listEntries)
	r.Get("/institutions/:id/runs/:runId/validate", g, a.validateRun)

	// hand-editing a generated timetable
	r.Post("/institutions/:id/runs/:runId/copy", g, a.copyRun)
	r.Post("/institutions/:id/runs/:runId/undo", g, a.undoRun)
	r.Get("/institutions/:id/runs/:runId/substitutes", g, a.substitutes)
	r.Post("/institutions/:id/runs/:runId/edits", g, a.editRun)
	r.Get("/institutions/:id/runs/:runId/unplaced", g, a.unplaced)
	r.Get("/institutions/:id/runs/:runId/entries/:entryId/alternatives", g, a.alternatives)
	r.Get("/institutions/:id/runs/:runId/lessons/:lessonId/options", g, a.addOptions)

	r.Post("/institutions/:id/runs/:runId/approve", g, a.approveRun)
	r.Get("/institutions/:id/approval", g, a.getApproval)
	r.Delete("/institutions/:id/approval", g, a.revokeApproval)

	r.Get("/institutions/:id/export", g, a.exportFile)
}
