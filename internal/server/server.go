// Package server wires the database, engine, API and pages into one Fiber app.
package server

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/limiter"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"

	"github.com/mrmhthegreat/timetable-generator/internal/ai"
	"github.com/mrmhthegreat/timetable-generator/internal/api"
	"github.com/mrmhthegreat/timetable-generator/internal/auth"
	"github.com/mrmhthegreat/timetable-generator/internal/mail"
	"github.com/mrmhthegreat/timetable-generator/internal/netlock"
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

	// Policy locks the site (and administrator powers) to IPs, countries and cities. nil = no lock.
	Policy *netlock.Policy
	// RequireLogin makes every page need a sign-in, whatever each institution's public_pages says.
	RequireLogin bool
	// RateLimit is the most requests one address may make per minute (0 = no limit).
	RateLimit int
	// ProxyHeader (e.g. X-Forwarded-For, CF-Connecting-IP) tells the app where the real client
	// address is when it runs behind a reverse proxy. TrustedProxies must list the proxies,
	// otherwise anybody could fake their address.
	ProxyHeader    string
	TrustedProxies []string

	// Mailer and PublicURL turn on password reset by email.
	Mailer    *mail.Mailer
	PublicURL string
	// ForceHTTPS redirects plain http to https and marks cookies Secure.
	ForceHTTPS bool
}

// securityHeaders adds the standard browser protections to every response.
func securityHeaders(c *fiber.Ctx) error {
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("X-Frame-Options", "DENY")
	c.Set("Referrer-Policy", "same-origin")
	c.Set("Permissions-Policy", "geolocation=(), camera=(), microphone=(), payment=()")
	c.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
	if c.Protocol() == "https" || c.Get("X-Forwarded-Proto") == "https" {
		c.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
	}
	return c.Next()
}

func New(cfg Config) (*fiber.App, *service.Generator) {
	gen := &service.Generator{Store: cfg.Store}
	if cfg.AI != nil {
		gen.AI = scheduler.Advisor(cfg.AI)
	}
	fc := fiber.Config{AppName: "timetable", BodyLimit: 20 << 20, ProxyHeader: cfg.ProxyHeader}
	if cfg.ProxyHeader != "" && len(cfg.TrustedProxies) > 0 {
		fc.EnableTrustedProxyCheck = true
		fc.TrustedProxies = cfg.TrustedProxies
	}
	app := fiber.New(fc)
	app.Use(recover.New())
	if !cfg.Quiet {
		app.Use(logger.New())
	}
	if cfg.ForceHTTPS {
		web.ForceSecureCookies = true
		app.Use(func(c *fiber.Ctx) error {
			if c.Protocol() == "https" || c.Get("X-Forwarded-Proto") == "https" || c.Path() == "/health" {
				return c.Next()
			}
			return c.Redirect("https://"+c.Hostname()+c.OriginalURL(), fiber.StatusPermanentRedirect)
		})
	}
	app.Use(securityHeaders)
	app.Use(cfg.Policy.Site()) // IP / country / city lock for the whole site
	if cfg.RateLimit > 0 {
		app.Use(limiter.New(limiter.Config{
			Max:          cfg.RateLimit,
			Expiration:   time.Minute,
			Next:         func(c *fiber.Ctx) bool { return c.Path() == "/health" },
			KeyGenerator: func(c *fiber.Ctx) string { return c.IP() },
			LimitReached: func(c *fiber.Ctx) error {
				return c.Status(fiber.StatusTooManyRequests).SendString("Too many requests. Please slow down and try again in a minute.")
			},
		}))
	}
	app.Get("/health", func(c *fiber.Ctx) error { return c.JSON(fiber.Map{"ok": true, "database": cfg.Store.Dialect}) })
	throttle := auth.NewThrottle() // one count of wrong passwords for both the API and the web login
	(&web.Web{Store: cfg.Store, Gen: gen, Throttle: throttle, SessionTTL: cfg.SessionTTL, AI: cfg.AI, AdminOK: cfg.Policy.AdminOK, RequireLogin: cfg.RequireLogin, Mailer: cfg.Mailer, PublicURL: cfg.PublicURL}).Register(app)
	(&api.API{Store: cfg.Store, Gen: gen, AI: cfg.AI, AdminKey: cfg.AdminKey, Throttle: throttle, SessionTTL: cfg.SessionTTL, AdminOK: cfg.Policy.AdminOK}).Register(app.Group("/api"))
	return app, gen
}
