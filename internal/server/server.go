// Package server wires the database, engine, API and pages into one Fiber app.
package server

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"

	"github.com/mrmhthegreat/timetable-generator/internal/ai"
	"github.com/mrmhthegreat/timetable-generator/internal/api"
	"github.com/mrmhthegreat/timetable-generator/internal/auth"
	"github.com/mrmhthegreat/timetable-generator/internal/scheduler"
	"github.com/mrmhthegreat/timetable-generator/internal/service"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
	"github.com/mrmhthegreat/timetable-generator/internal/web"
)

type Config struct {
	Store    *store.Store
	AI       *ai.Ollama // nil = no AI
	AdminKey string     // empty = open API (local use only)
	Quiet    bool       // no request logging (tests)
	// SessionTTL is how long a login lasts (default 12 hours).
	SessionTTL time.Duration
}

func New(cfg Config) (*fiber.App, *service.Generator) {
	gen := &service.Generator{Store: cfg.Store}
	if cfg.AI != nil {
		gen.AI = scheduler.Advisor(cfg.AI)
	}
	app := fiber.New(fiber.Config{AppName: "timetable", BodyLimit: 20 << 20})
	app.Use(recover.New())
	if !cfg.Quiet {
		app.Use(logger.New())
	}
	app.Get("/health", func(c *fiber.Ctx) error { return c.JSON(fiber.Map{"ok": true, "database": cfg.Store.Dialect}) })
	throttle := auth.NewThrottle() // one count of wrong passwords for both the API and the web login
	(&web.Web{Store: cfg.Store, Gen: gen, Throttle: throttle, SessionTTL: cfg.SessionTTL, AI: cfg.AI}).Register(app)
	(&api.API{Store: cfg.Store, Gen: gen, AI: cfg.AI, AdminKey: cfg.AdminKey, Throttle: throttle, SessionTTL: cfg.SessionTTL}).Register(app.Group("/api"))
	return app, gen
}
