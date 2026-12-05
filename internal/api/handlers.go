package api

import (
	"context"

	"github.com/gofiber/fiber/v2"

	"github.com/mrmhthegreat/timetable-generator/internal/scheduler"
	"github.com/mrmhthegreat/timetable-generator/internal/service"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

// ---- institutions ----

type periodIn struct {
	Label   string                     `json:"label"`
	IsBreak bool                       `json:"is_break"`
	Start   string                     `json:"start"` // shorthand for times.default
	End     string                     `json:"end"`
	Times   map[string]store.TimeRange `json:"times"` // {"default": {...}, "ramadan": {...}}
}

func (p periodIn) toPeriod() store.Period {
	t := map[string]store.TimeRange{}
	for k, v := range p.Times {
		t[k] = v
	}
	if _, ok := t["default"]; !ok && p.Start != "" {
		t["default"] = store.TimeRange{Start: p.Start, End: p.End}
	}
	return store.Period{Label: p.Label, IsBreak: p.IsBreak, Times: t}
}

func (a *API) createInstitution(c *fiber.Ctx) error {
	var b struct {
		Name        string            `json:"name"`
		Kind        string            `json:"kind"`
		Preset      string            `json:"preset"`
		WorkingDays []int             `json:"working_days"`
		Rules       *scheduler.Rules  `json:"rules"`
		Meta        map[string]string `json:"meta"`
		Periods     []periodIn        `json:"periods"`
	}
	if err := body(c, &b); err != nil {
		return fail(c, err)
	}
	var ps []store.Period
	for _, p := range b.Periods {
		ps = append(ps, p.toPeriod())
	}
	key, hash := "", ""
	if a.AdminKey != "" {
		key = newKey()
		hash = store.HashKey(key)
	}
	in, err := service.CreateInstitution(c.UserContext(), a.Store, service.InstitutionSpec{
		Name: b.Name, Kind: b.Kind, Preset: b.Preset, WorkingDays: b.WorkingDays, Rules: b.Rules, Meta: b.Meta, Periods: ps,
	}, hash)
	if err != nil {
		return fail(c, err)
	}
	a.audit(c, in.ID, "institution.create", in.Name)
	resp := fiber.Map{"institution": in}
	if key != "" {
		resp["api_key"] = key // shown once; only its hash is stored
		resp["note"] = "save this api_key now: it works only for this institution and cannot be shown again"
	}
	return c.Status(201).JSON(resp)
}

func (a *API) listInstitutions(c *fiber.Ctx) error {
	ctx := c.UserContext()
	if p := a.who(c); p.Role != store.RoleAdmin { // everyone else sees only their own institution
		in, err := a.Store.GetInstitution(ctx, p.InstitutionID)
		if err != nil {
			return fail(c, err)
		}
		return c.JSON([]store.Institution{in})
	}
	out, err := a.Store.ListInstitutions(ctx)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(out)
}

func (a *API) getInstitution(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	in, err := a.Store.GetInstitution(c.UserContext(), id)
	if err != nil {
		return fail(c, err)
	}
	ps, err := a.Store.ListPeriods(c.UserContext(), id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(fiber.Map{"institution": in, "profiles": store.ProfileNames(ps)})
}

// PUT/PATCH /institutions/:id : send only what you want to change.
func (a *API) updateInstitution(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	var b struct {
		Name          *string            `json:"name"`
		Kind          *string            `json:"kind"`
		WorkingDays   *[]int             `json:"working_days"`
		ActiveProfile *string            `json:"active_profile"`
		Rules         *scheduler.Rules   `json:"rules"`
		Meta          *map[string]string `json:"meta"`
		PublicPages   *bool              `json:"public_pages"`
		Locked        *bool              `json:"locked"`
	}
	if err := body(c, &b); err != nil {
		return fail(c, err)
	}
	ctx := c.UserContext()
	in, err := a.Store.GetInstitution(ctx, id)
	if err != nil {
		return fail(c, err)
	}
	if in.Locked && (b.Locked == nil || *b.Locked) {
		return fail(c, service.FrozenError{}) // unfreeze first: {"locked": false}
	}
	if b.Locked != nil && *b.Locked != in.Locked {
		if err := a.Store.SetInstitutionLocked(ctx, id, *b.Locked); err != nil {
			return fail(c, err)
		}
		in.Locked = *b.Locked
		action := "institution.freeze"
		if !in.Locked {
			action = "institution.unfreeze"
		}
		a.audit(c, id, action, "")
	}
	if b.Name != nil {
		in.Name = *b.Name
	}
	if b.Kind != nil {
		in.Kind = *b.Kind
	}
	if b.WorkingDays != nil {
		in.WorkingDays = *b.WorkingDays
	}
	if b.ActiveProfile != nil {
		ps, err := a.Store.ListPeriods(ctx, id)
		if err != nil {
			return fail(c, err)
		}
		found := false
		for _, n := range store.ProfileNames(ps) {
			found = found || n == *b.ActiveProfile
		}
		if !found && *b.ActiveProfile != "default" {
			return fail(c, badRequest("unknown bell-schedule profile; known: "+join(store.ProfileNames(ps))))
		}
		in.ActiveProfile = *b.ActiveProfile
	}
	if b.Rules != nil {
		in.Rules = *b.Rules
	}
	if b.Meta != nil {
		in.Meta = *b.Meta
	}
	if b.PublicPages != nil {
		in.PublicPages = *b.PublicPages
	}
	if err := a.Store.UpdateInstitution(ctx, in); err != nil {
		return fail(c, err)
	}
	a.audit(c, id, "institution.update", string(c.Body()))
	return c.JSON(in)
}

func join(xs []string) string {
	out := ""
	for i, x := range xs {
		if i > 0 {
			out += ", "
		}
		out += x
	}
	return out
}

func (a *API) rotateKey(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	if a.AdminKey == "" {
		return fail(c, badRequest("API keys are off: start the server with ADMIN_KEY to use them"))
	}
	key := newKey()
	if err := a.Store.SetKeyHash(c.UserContext(), id, store.HashKey(key)); err != nil {
		return fail(c, err)
	}
	a.audit(c, id, "institution.rotate_key", "")
	return c.JSON(fiber.Map{"api_key": key, "note": "the old key no longer works"})
}

// ---- bell schedule ----

func (a *API) setPeriods(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	var b struct {
		Periods []periodIn `json:"periods"`
	}
	if err := body(c, &b); err != nil {
		return fail(c, err)
	}
	var ps []store.Period
	for _, p := range b.Periods {
		ps = append(ps, p.toPeriod())
	}
	if err := a.Store.SetPeriods(c.UserContext(), id, ps); err != nil {
		return fail(c, err)
	}
	out, err := a.Store.ListPeriods(c.UserContext(), id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(out)
}

func (a *API) listPeriods(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	out, err := a.Store.ListPeriods(c.UserContext(), id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(out)
}

// ---- rooms / teachers / groups / subjects share one set of routes ----

type ops struct {
	create func(ctx context.Context, s *store.Store, inst int64, raw []byte) (any, error)
	list   func(ctx context.Context, s *store.Store, inst int64) (any, error)
	update func(ctx context.Context, s *store.Store, inst, id int64, raw []byte) error
}

func (a *API) resource(r fiber.Router, plural, kind string, o ops) {
	base := "/institutions/:id/" + plural
	r.Post(base, a.guard, func(c *fiber.Ctx) error {
		id, err := pathID(c, "id")
		if err != nil {
			return fail(c, err)
		}
		out, err := o.create(c.UserContext(), a.Store, id, c.Body())
		if err != nil {
			return fail(c, err)
		}
		return c.Status(201).JSON(out)
	})
	r.Get(base, a.guard, func(c *fiber.Ctx) error {
		id, err := pathID(c, "id")
		if err != nil {
			return fail(c, err)
		}
		out, err := o.list(c.UserContext(), a.Store, id)
		if err != nil {
			return fail(c, err)
		}
		return c.JSON(out)
	})
	r.Put(base+"/:rid", a.guard, func(c *fiber.Ctx) error {
		id, err := pathID(c, "id")
		if err != nil {
			return fail(c, err)
		}
		rid, err := pathID(c, "rid")
		if err != nil {
			return fail(c, err)
		}
		if err := o.update(c.UserContext(), a.Store, id, rid, c.Body()); err != nil {
			return fail(c, err)
		}
		return c.SendStatus(204)
	})
	r.Delete(base+"/:rid", a.guard, func(c *fiber.Ctx) error {
		id, err := pathID(c, "id")
		if err != nil {
			return fail(c, err)
		}
		rid, err := pathID(c, "rid")
		if err != nil {
			return fail(c, err)
		}
		if err := a.Store.Delete(c.UserContext(), id, kind, rid); err != nil {
			return fail(c, err)
		}
		return c.SendStatus(204)
	})
}

func parse[T any](raw []byte) (T, error) {
	var v T
	if len(raw) == 0 {
		return v, badRequest("a JSON body is required")
	}
	if err := jsonUnmarshal(raw, &v); err != nil {
		return v, badRequest("invalid JSON: " + err.Error())
	}
	return v, nil
}

var roomOps = ops{
	create: func(ctx context.Context, s *store.Store, inst int64, raw []byte) (any, error) {
		v, err := parse[store.Room](raw)
		if err != nil {
			return nil, err
		}
		return s.CreateRoom(ctx, inst, v)
	},
	list: func(ctx context.Context, s *store.Store, inst int64) (any, error) { return s.ListRooms(ctx, inst) },
	update: func(ctx context.Context, s *store.Store, inst, id int64, raw []byte) error {
		v, err := parse[store.Room](raw)
		if err != nil {
			return err
		}
		v.ID = id
		return s.UpdateRoom(ctx, inst, v)
	},
}

var teacherOps = ops{
	create: func(ctx context.Context, s *store.Store, inst int64, raw []byte) (any, error) {
		v, err := parse[store.Teacher](raw)
		if err != nil {
			return nil, err
		}
		return s.CreateTeacher(ctx, inst, v)
	},
	list: func(ctx context.Context, s *store.Store, inst int64) (any, error) { return s.ListTeachers(ctx, inst) },
	update: func(ctx context.Context, s *store.Store, inst, id int64, raw []byte) error {
		v, err := parse[store.Teacher](raw)
		if err != nil {
			return err
		}
		v.ID = id
		return s.UpdateTeacher(ctx, inst, v)
	},
}

var groupOps = ops{
	create: func(ctx context.Context, s *store.Store, inst int64, raw []byte) (any, error) {
		v, err := parse[store.Group](raw)
		if err != nil {
			return nil, err
		}
		return s.CreateGroup(ctx, inst, v)
	},
	list: func(ctx context.Context, s *store.Store, inst int64) (any, error) { return s.ListGroups(ctx, inst) },
	update: func(ctx context.Context, s *store.Store, inst, id int64, raw []byte) error {
		v, err := parse[store.Group](raw)
		if err != nil {
			return err
		}
		v.ID = id
		return s.UpdateGroup(ctx, inst, v)
	},
}

var subjectOps = ops{
	create: func(ctx context.Context, s *store.Store, inst int64, raw []byte) (any, error) {
		v, err := parse[store.Subject](raw)
		if err != nil {
			return nil, err
		}
		return s.CreateSubject(ctx, inst, v)
	},
	list: func(ctx context.Context, s *store.Store, inst int64) (any, error) { return s.ListSubjects(ctx, inst) },
	update: func(ctx context.Context, s *store.Store, inst, id int64, raw []byte) error {
		v, err := parse[store.Subject](raw)
		if err != nil {
			return err
		}
		v.ID = id
		return s.UpdateSubject(ctx, inst, v)
	},
}

// ---- unavailable times ----

// PUT /institutions/:id/unavailable/:kind/:rid  {"slots":[{"day":0,"period":1}]}
// kind = teacher | room | group. Replaces that item's list.
func (a *API) setUnavailable(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	rid, err := pathID(c, "rid")
	if err != nil {
		return fail(c, err)
	}
	var b struct {
		Slots []struct {
			Day    int `json:"day"`
			Period int `json:"period"`
		} `json:"slots"`
	}
	if err := body(c, &b); err != nil {
		return fail(c, err)
	}
	slots := make([][2]int, 0, len(b.Slots))
	for _, s := range b.Slots {
		slots = append(slots, [2]int{s.Day, s.Period})
	}
	if err := a.Store.SetUnavailable(c.UserContext(), id, c.Params("kind"), rid, slots); err != nil {
		return fail(c, err)
	}
	return c.SendStatus(204)
}

func (a *API) listUnavailable(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	out, err := a.Store.ListUnavailable(c.UserContext(), id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(out)
}
