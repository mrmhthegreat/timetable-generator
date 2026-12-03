package web

import (
	"context"
	"net/url"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/mrmhthegreat/timetable-generator/internal/ai"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

// AdminPage is the data behind /admin (the administrator dashboard).
// It is separate from Page so the page template does not accumulate
// admin-only fields; the base layout only needs User + Inst, which both
// structs carry.
type AdminPage struct {
	User       *store.User
	Inst       store.Institution // empty on /admin; kept so base.html's title logic still works
	CSRF       string
	Plain      bool
	Stats      AdminStats
	Insts      []store.Institution
	Users      []store.User
	Audit      []store.AuditRow
	AuditLimit int
	InstNames  map[int64]string
	AI         *adminAIState
	Version    string
	Dialect    string
}

type AdminStats struct {
	Institutions int
	Users        int
	UsersActive  int
	Runs         int
	RunsDone     int
}

type adminAIState struct {
	Configured bool
	Reachable  bool
	Model      string
	HasModel   bool
	Error      string
}

// adminPage renders /admin. Anonymous visitors are sent to /login first;
// signed-in non-admins get a 403. Admins see tiles + tables pulling from
// every institution, the full user list, the global audit feed, and a quick
// AI status probe (5-second timeout, never blocks the page if Ollama is slow).
func (w *Web) adminPage(c *fiber.Ctx) error {
	u, _ := w.session(c)
	if u == nil {
		return c.Redirect("/login?next=" + url.QueryEscape(c.OriginalURL()))
	}
	if u.Role != store.RoleAdmin {
		return c.Status(403).SendString("This page needs an administrator account.")
	}

	ctx, cancel := context.WithTimeout(c.UserContext(), 10*time.Second)
	defer cancel()

	pg := AdminPage{User: u, InstNames: map[int64]string{}, AuditLimit: 25, Version: Version, Dialect: w.Store.Dialect}

	if insts, err := w.Store.ListInstitutions(ctx); err == nil {
		pg.Insts = insts
		pg.Stats.Institutions = len(insts)
		for _, in := range insts {
			pg.InstNames[in.ID] = in.Name
		}
	}

	if users, err := w.Store.ListUsers(ctx, 0); err == nil {
		pg.Users = users
		pg.Stats.Users = len(users)
		for _, u := range users {
			if u.Active {
				pg.Stats.UsersActive++
			}
		}
	}

	if t, err := w.Store.CountRuns(ctx); err == nil {
		pg.Stats.Runs, pg.Stats.RunsDone = t.Total, t.Done
	}

	if audit, err := w.Store.ListAllAudit(ctx, pg.AuditLimit); err == nil {
		pg.Audit = audit
	}

	pg.AI = probeAI(ctx, w.AI)

	return w.render(c, "admin.html", pg)
}

// probeAI returns a short summary of the Ollama helper. If AI is not
// configured, it returns a zero-value struct with Configured=false. If
// Ollama is not reachable within 5 seconds, the page still renders —
// Reachable=false.
func probeAI(ctx context.Context, helper *ai.Ollama) *adminAIState {
	if helper == nil {
		return &adminAIState{}
	}
	st := &adminAIState{Configured: true, Model: helper.Model}
	sub, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	s := helper.Status(sub)
	st.Reachable = s.Reachable
	st.HasModel = s.HasModel
	st.Error = s.Error
	return st
}
