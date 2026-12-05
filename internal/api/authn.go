package api

import (
	"crypto/subtle"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"

	"github.com/mrmhthegreat/timetable-generator/internal/auth"
	"github.com/mrmhthegreat/timetable-generator/internal/service"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

// Principal is who is making the request.
type Principal struct {
	UserID        int64  `json:"user_id"`
	Username      string `json:"username"`
	Role          string `json:"role"`
	InstitutionID int64  `json:"institution_id"` // 0 for admins
	Via           string `json:"via"`            // session | admin-key | tenant-key | open
}

func (p Principal) actor() string {
	if p.Username != "" {
		return p.Username
	}
	return p.Via
}

func (a *API) who(c *fiber.Ctx) Principal {
	p, _ := c.Locals("principal").(Principal)
	return p
}

func unauthorized(c *fiber.Ctx, msg string) error {
	return c.Status(401).JSON(fiber.Map{"error": msg})
}

// credential reads a login token or API key from the request.
func credential(c *fiber.Ctx) string {
	if k := c.Get("X-API-Key"); k != "" {
		return k
	}
	if h := c.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// auth identifies the caller. Three kinds of credential:
//   - a login token ("ses_...") from POST /auth/login: a person with a role
//   - the admin API key (ADMIN_KEY): a script with full power
//   - an institution's own API key: a script for that one institution
//
// With no ADMIN_KEY and no users at all, the API is open (convenient on your
// own computer). Creating the first user, or setting ADMIN_KEY, closes it.
func (a *API) auth(c *fiber.Ctx) error {
	ctx := c.UserContext()
	if raw := credential(c); raw != "" {
		if strings.HasPrefix(raw, "ses_") {
			u, err := a.Store.UserBySession(ctx, auth.HashToken(raw))
			if err != nil {
				return unauthorized(c, "your login has expired or is invalid: log in again (POST /api/auth/login)")
			}
			if u.Role == store.RoleAdmin && !a.adminOK(c) {
				return adminBlocked(c)
			}
			c.Locals("principal", Principal{UserID: u.ID, Username: u.Username, Role: u.Role, InstitutionID: u.InstitutionID, Via: "session"})
			c.Locals("token", raw)
			return c.Next()
		}
		if a.AdminKey != "" && subtle.ConstantTimeCompare([]byte(raw), []byte(a.AdminKey)) == 1 {
			if !a.adminOK(c) {
				return adminBlocked(c)
			}
			c.Locals("principal", Principal{Role: store.RoleAdmin, Via: "admin-key"})
			return c.Next()
		}
		if id, err := a.Store.InstitutionByKeyHash(ctx, store.HashKey(raw)); err == nil {
			c.Locals("principal", Principal{Username: "api-key", Role: store.RoleOwner, InstitutionID: id, Via: "tenant-key"})
			return c.Next()
		}
		return unauthorized(c, "wrong API key or login token")
	}
	if a.AdminKey == "" {
		has, err := a.Store.HasUsers(ctx)
		if err != nil {
			return fail(c, err)
		}
		if !has {
			c.Locals("principal", Principal{Role: store.RoleAdmin, Via: "open"})
			return c.Next()
		}
	}
	return unauthorized(c, "log in first (POST /api/auth/login) or send an API key in the X-API-Key header")
}

// requiredRole: what a route needs.
//   - viewer: reading
//   - editor: changing data, importing, generating, hand-editing
//   - owner:  approving, settings, users, keys, the audit trail
func requiredRole(method, path string) string {
	for _, p := range []string{"/approve", "/approval", "/rotate-key", "/users", "/audit"} {
		if strings.Contains(path, p) {
			return store.RoleOwner
		}
	}
	if method == fiber.MethodGet || method == fiber.MethodHead {
		return store.RoleViewer
	}
	if (method == fiber.MethodPut || method == fiber.MethodPatch) && strings.HasSuffix(path, "/institutions/:id") {
		return store.RoleOwner
	}
	return store.RoleEditor
}

// guard keeps everyone inside their own institution and enforces the role.
func (a *API) guard(c *fiber.Ctx) error {
	p := a.who(c)
	if p.Role != store.RoleAdmin {
		id, err := pathID(c, "id")
		if err != nil || id != p.InstitutionID {
			return c.Status(403).JSON(fiber.Map{"error": "you do not have access to this institution"})
		}
	}
	need := requiredRole(c.Method(), c.Route().Path)
	if !auth.Allows(p.Role, need) {
		return c.Status(403).JSON(fiber.Map{"error": "your role (" + p.Role + ") cannot do this: it needs " + need})
	}
	// A frozen institution accepts no changes (people, keys and the freeze switch itself excepted).
	if m := c.Method(); m != fiber.MethodGet && m != fiber.MethodHead {
		rp := c.Route().Path
		if !strings.HasSuffix(rp, "/institutions/:id") && !strings.Contains(rp, "/users") && !strings.Contains(rp, "/rotate-key") {
			if id, err := pathID(c, "id"); err == nil {
				if in, err := a.Store.GetInstitution(c.UserContext(), id); err == nil && in.Locked {
					return fail(c, service.FrozenError{})
				}
			}
		}
	}
	return c.Next()
}

func (a *API) adminOnly(c *fiber.Ctx) error {
	if a.who(c).Role != store.RoleAdmin {
		return c.Status(403).JSON(fiber.Map{"error": "this needs an administrator"})
	}
	return c.Next()
}

// audit records an action. A failure to write the log never blocks the real work.
func (a *API) audit(c *fiber.Ctx, instID int64, action, detail string) {
	p := a.who(c)
	if err := a.Store.Audit(c.UserContext(), instID, p.UserID, p.actor(), action, detail); err != nil {
		c.Context().Logger().Printf("audit: %v", err)
	}
}

// ---- login / logout / me / password ----

func (a *API) login(c *fiber.Ctx) error {
	var b struct{ Username, Password, Code string }
	if err := body(c, &b); err != nil {
		return fail(c, err)
	}
	ctx := c.UserContext()
	name := strings.ToLower(strings.TrimSpace(b.Username))
	userKey, ipKey := "u:"+name, "ip:"+c.IP()
	for _, k := range []struct {
		l   *auth.Limiter
		key string
	}{{a.Throttle.User, userKey}, {a.Throttle.IP, ipKey}} {
		if blocked, wait := k.l.Blocked(k.key); blocked {
			c.Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
			return c.Status(429).JSON(fiber.Map{"error": "too many wrong passwords: wait " + wait.Round(1e9).String() + " and try again"})
		}
	}
	u, hash, err := a.Store.UserByUsername(ctx, name)
	if err != nil {
		auth.BurnTime(b.Password) // same delay as a real check: usernames stay private
	}
	if err != nil || !auth.CheckPassword(hash, b.Password) || !u.Active {
		a.Throttle.User.Fail(userKey)
		a.Throttle.IP.Fail(ipKey)
		_ = a.Store.Audit(ctx, u.InstitutionID, u.ID, name, "auth.login_failed", "ip "+c.IP())
		return unauthorized(c, "wrong username or password")
	}
	if u.Role == store.RoleAdmin && !a.adminOK(c) {
		_ = a.Store.Audit(ctx, u.InstitutionID, u.ID, u.Username, "auth.admin_blocked", "ip "+c.IP())
		return adminBlocked(c)
	}
	if required, ok := auth.SecondFactor(ctx, a.Store, u.ID, b.Code); required && !ok {
		a.Throttle.User.Fail(userKey)
		a.Throttle.IP.Fail(ipKey)
		_ = a.Store.Audit(ctx, u.InstitutionID, u.ID, u.Username, "auth.2fa_failed", "ip "+c.IP())
		return unauthorized(c, "wrong or missing authentication code: send the 6-digit code from your authenticator app as \"code\"")
	}
	a.Throttle.User.Reset(userKey)
	token, tokenHash := auth.NewToken()
	exp, err := a.Store.CreateSession(ctx, u.ID, tokenHash, a.SessionTTL)
	if err != nil {
		return fail(c, err)
	}
	a.Store.TouchLogin(ctx, u.ID)
	_ = a.Store.Audit(ctx, u.InstitutionID, u.ID, u.Username, "auth.login", "ip "+c.IP())
	return c.JSON(fiber.Map{"token": token, "expires_at": exp.Format("2006-01-02T15:04:05Z07:00"), "user": u})
}

func (a *API) logout(c *fiber.Ctx) error {
	if tok, ok := c.Locals("token").(string); ok {
		if err := a.Store.DeleteSession(c.UserContext(), auth.HashToken(tok)); err != nil {
			return fail(c, err)
		}
	}
	return c.SendStatus(204)
}

func (a *API) me(c *fiber.Ctx) error {
	p := a.who(c)
	out := fiber.Map{"principal": p}
	if p.UserID != 0 {
		if u, err := a.Store.GetUser(c.UserContext(), p.UserID); err == nil {
			out["user"] = u
		}
	}
	return c.JSON(out)
}

func (a *API) changePassword(c *fiber.Ctx) error {
	p := a.who(c)
	if p.Via != "session" {
		return fail(c, badRequest("only a logged-in person can change a password (API keys have none)"))
	}
	var b struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if err := body(c, &b); err != nil {
		return fail(c, err)
	}
	ctx := c.UserContext()
	u, hash, err := a.Store.UserByUsername(ctx, p.Username)
	if err != nil {
		return fail(c, err)
	}
	if !auth.CheckPassword(hash, b.Current) {
		return unauthorized(c, "the current password is wrong")
	}
	nh, err := auth.HashPassword(b.New)
	if err != nil {
		return fail(c, err)
	}
	if err := a.Store.UpdateUser(ctx, 0, u.ID, store.UserChange{PasswordHash: &nh}); err != nil { // also logs out every session
		return fail(c, err)
	}
	token, tokenHash := auth.NewToken()
	exp, err := a.Store.CreateSession(ctx, u.ID, tokenHash, a.SessionTTL)
	if err != nil {
		return fail(c, err)
	}
	a.audit(c, u.InstitutionID, "auth.password", "")
	return c.JSON(fiber.Map{"token": token, "expires_at": exp.Format("2006-01-02T15:04:05Z07:00"), "note": "all other logins were signed out"})
}

// ---- user management ----

type userBody struct {
	Username      string `json:"username"`
	Password      string `json:"password"`
	Role          string `json:"role"`
	DisplayName   string `json:"display_name"`
	InstitutionID int64  `json:"institution_id"`
	Email         string `json:"email"` // for password reset links
}

func (a *API) makeUser(c *fiber.Ctx, instID int64, b userBody) error {
	if b.Email != "" && !validEmail(b.Email) {
		return fail(c, badRequest("email is not a valid address"))
	}
	hash, err := auth.HashPassword(b.Password)
	if err != nil {
		return fail(c, err)
	}
	u, err := a.Store.CreateUser(c.UserContext(), store.User{Username: b.Username, DisplayName: b.DisplayName, Role: b.Role, InstitutionID: instID}, hash)
	if err != nil {
		return fail(c, err)
	}
	if b.Email != "" {
		if err := a.Store.SetEmail(c.UserContext(), u.ID, b.Email); err != nil {
			return fail(c, err)
		}
	}
	a.audit(c, instID, "user.create", u.Username+" ("+u.Role+")")
	return c.Status(201).JSON(u)
}

// POST /institutions/:id/users : an owner adds people to their own institution.
func (a *API) createUser(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	var b userBody
	if err := body(c, &b); err != nil {
		return fail(c, err)
	}
	if b.Role == store.RoleAdmin {
		return fail(c, badRequest("only an administrator can create administrators"))
	}
	if _, err := a.Store.GetInstitution(c.UserContext(), id); err != nil {
		return fail(c, err)
	}
	return a.makeUser(c, id, b)
}

// POST /users : an administrator adds anyone, anywhere (including other administrators).
func (a *API) createAnyUser(c *fiber.Ctx) error {
	var b userBody
	if err := body(c, &b); err != nil {
		return fail(c, err)
	}
	if b.Role == store.RoleAdmin {
		b.InstitutionID = 0
	}
	return a.makeUser(c, b.InstitutionID, b)
}

func (a *API) listUsers(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	out, err := a.Store.ListUsers(c.UserContext(), id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(out)
}

func (a *API) listAllUsers(c *fiber.Ctx) error {
	out, err := a.Store.ListUsers(c.UserContext(), 0)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(out)
}

// changeUser: {display_name?, role?, active?, new_password?}
func (a *API) changeUser(c *fiber.Ctx, instID int64) error {
	uid, err := pathID(c, "uid")
	if err != nil {
		return fail(c, err)
	}
	var b struct {
		DisplayName *string `json:"display_name"`
		Role        *string `json:"role"`
		Active      *bool   `json:"active"`
		NewPassword *string `json:"new_password"`
		Email       *string `json:"email"`
		Disable2FA  bool    `json:"disable_2fa"` // recovery: someone lost their authenticator
	}
	if err := body(c, &b); err != nil {
		return fail(c, err)
	}
	p := a.who(c)
	if uid == p.UserID && (b.Role != nil || b.Active != nil) {
		return fail(c, badRequest("you cannot change your own role or switch yourself off (you could lock yourself out)"))
	}
	if b.Role != nil && *b.Role == store.RoleAdmin && p.Role != store.RoleAdmin {
		return fail(c, badRequest("only an administrator can make administrators"))
	}
	ch := store.UserChange{DisplayName: b.DisplayName, Role: b.Role, Active: b.Active}
	if b.NewPassword != nil {
		h, err := auth.HashPassword(*b.NewPassword)
		if err != nil {
			return fail(c, err)
		}
		ch.PasswordHash = &h
	}
	if b.Email != nil && *b.Email != "" && !validEmail(*b.Email) {
		return fail(c, badRequest("email is not a valid address"))
	}
	if err := a.Store.UpdateUser(c.UserContext(), instID, uid, ch); err != nil {
		return fail(c, err)
	}
	// (the user is known to be in scope now: UpdateUser refuses other institutions' people)
	if b.Email != nil {
		if err := a.Store.SetEmail(c.UserContext(), uid, *b.Email); err != nil {
			return fail(c, err)
		}
	}
	if b.Disable2FA {
		if err := a.Store.SetTOTP(c.UserContext(), uid, "", false); err != nil {
			return fail(c, err)
		}
		a.audit(c, instID, "user.2fa_disabled", "user "+strconv.FormatInt(uid, 10))
	}
	a.audit(c, instID, "user.update", "user "+strconv.FormatInt(uid, 10))
	return c.SendStatus(204)
}

func (a *API) updateUser(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	return a.changeUser(c, id)
}
func (a *API) updateAnyUser(c *fiber.Ctx) error { return a.changeUser(c, 0) }

func (a *API) removeUser(c *fiber.Ctx, instID int64) error {
	uid, err := pathID(c, "uid")
	if err != nil {
		return fail(c, err)
	}
	if uid == a.who(c).UserID {
		return fail(c, badRequest("you cannot delete yourself"))
	}
	if err := a.Store.DeleteUser(c.UserContext(), instID, uid); err != nil {
		return fail(c, err)
	}
	a.audit(c, instID, "user.delete", "user "+strconv.FormatInt(uid, 10))
	return c.SendStatus(204)
}

func (a *API) deleteUser(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	return a.removeUser(c, id)
}
func (a *API) deleteAnyUser(c *fiber.Ctx) error { return a.removeUser(c, 0) }

func (a *API) listAudit(c *fiber.Ctx) error {
	id, err := pathID(c, "id")
	if err != nil {
		return fail(c, err)
	}
	out, err := a.Store.ListAudit(c.UserContext(), id, c.QueryInt("limit", 100))
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(out)
}

func validEmail(e string) bool {
	e = strings.TrimSpace(e)
	at := strings.LastIndex(e, "@")
	return len(e) <= 254 && at > 0 && at < len(e)-3 && strings.Contains(e[at:], ".") && !strings.ContainsAny(e, " \r\n\t,;<>")
}
