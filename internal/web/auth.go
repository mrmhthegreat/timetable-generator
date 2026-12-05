package web

import (
	"crypto/subtle"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/mrmhthegreat/timetable-generator/internal/auth"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

const cookieName = "tt_session"

// session returns the signed-in person (from the cookie) and their token.
func (w *Web) session(c *fiber.Ctx) (*store.User, string) {
	tok := c.Cookies(cookieName)
	if !strings.HasPrefix(tok, "ses_") {
		return nil, ""
	}
	u, err := w.Store.UserBySession(c.UserContext(), auth.HashToken(tok))
	if err != nil {
		return nil, ""
	}
	if u.Role == store.RoleAdmin && !w.adminOK(c) {
		return nil, "" // an administrator session is only honoured from allowed networks
	}
	return &u, tok
}

func canAccess(u *store.User, inst store.Institution) bool {
	return u != nil && (u.Role == store.RoleAdmin || u.InstitutionID == inst.ID)
}

// gate protects institutions that switched off public viewing.
// done=true means a response (redirect or error) was already written.
func (w *Web) gate(c *fiber.Ctx, inst store.Institution) (done bool, err error) {
	if inst.PublicPages && !w.RequireLogin {
		return false, nil
	}
	u, _ := w.session(c)
	if canAccess(u, inst) {
		return false, nil
	}
	if u != nil {
		return true, c.Status(403).SendString("You do not have access to this institution.")
	}
	return true, c.Redirect("/login?next=" + url.QueryEscape(c.OriginalURL()))
}

// editor requires a signed-in person who may change this institution's timetables.
func (w *Web) editor(c *fiber.Ctx, inst store.Institution) (u *store.User, token string, done bool, err error) {
	u, token = w.session(c)
	if u == nil {
		return nil, "", true, c.Redirect("/login?next=" + url.QueryEscape(c.OriginalURL()))
	}
	if !canAccess(u, inst) || !auth.Allows(u.Role, store.RoleEditor) {
		return nil, "", true, c.Status(403).SendString("Editing needs an editor, owner or administrator account for this institution.")
	}
	if inst.Locked {
		return nil, "", true, c.Status(423).SendString("This institution is frozen, so nothing can be changed. An owner can unfreeze it.")
	}
	return u, token, false, nil
}

func (w *Web) csrfOK(c *fiber.Ctx, token string) bool {
	return subtle.ConstantTimeCompare([]byte(c.FormValue("csrf")), []byte(auth.CSRFToken(token))) == 1
}

// safeNext only allows redirects to a path on this site.
func safeNext(n string) string {
	if !strings.HasPrefix(n, "/") || strings.HasPrefix(n, "//") || strings.ContainsAny(n, "\\\r\n") {
		return "/"
	}
	return n
}

// ForceSecureCookies marks the session cookie Secure even when the request looks like plain http (set when HTTPS is enforced).
var ForceSecureCookies bool

func secure(c *fiber.Ctx) bool {
	return ForceSecureCookies || c.Protocol() == "https" || c.Get("X-Forwarded-Proto") == "https"
}

func (w *Web) loginForm(c *fiber.Ctx) error {
	pg := Page{Next: safeNext(c.Query("next", "/")), Plain: true, CanReset: w.resetOn()}
	if c.Query("reset") == "1" {
		pg.Notice = "Your password was changed. Sign in with the new one."
	}
	return w.render(c, "login.html", pg)
}

func (w *Web) login(c *fiber.Ctx) error {
	next := safeNext(c.FormValue("next", "/"))
	name := strings.ToLower(strings.TrimSpace(c.FormValue("username")))
	pw := c.FormValue("password")
	ctx := c.UserContext()
	fail := func(status int, msg string) error {
		c.Status(status)
		return w.render(c, "login.html", Page{Next: next, Error: msg, Username: name, Plain: true, CanReset: w.resetOn()})
	}
	th := w.Throttle
	uk, ik := "u:"+name, "ip:"+c.IP()
	for _, k := range []struct {
		l   *auth.Limiter
		key string
	}{{th.User, uk}, {th.IP, ik}} {
		if blocked, wait := k.l.Blocked(k.key); blocked {
			return fail(429, "Too many wrong passwords. Please wait "+wait.Round(time.Second).String()+" and try again.")
		}
	}
	u, hash, err := w.Store.UserByUsername(ctx, name)
	if err != nil {
		auth.BurnTime(pw)
	}
	if err != nil || !auth.CheckPassword(hash, pw) || !u.Active {
		th.User.Fail(uk)
		th.IP.Fail(ik)
		_ = w.Store.Audit(ctx, u.InstitutionID, u.ID, name, "auth.login_failed", "web, ip "+c.IP())
		return fail(401, "Wrong username or password.")
	}
	if u.Role == store.RoleAdmin && !w.adminOK(c) {
		_ = w.Store.Audit(ctx, u.InstitutionID, u.ID, u.Username, "auth.admin_blocked", "web, ip "+c.IP())
		return fail(403, "Administrator sign-in is not allowed from this network or location.")
	}
	if required, ok := auth.SecondFactor(ctx, w.Store, u.ID, c.FormValue("code")); required && !ok {
		th.User.Fail(uk)
		th.IP.Fail(ik)
		_ = w.Store.Audit(ctx, u.InstitutionID, u.ID, u.Username, "auth.2fa_failed", "web, ip "+c.IP())
		return fail(401, "Wrong or missing authentication code. Enter the 6-digit code from your authenticator app.")
	}
	th.User.Reset(uk)
	token, tokenHash := auth.NewToken()
	ttl := w.SessionTTL
	if ttl <= 0 {
		ttl = 12 * time.Hour
	}
	exp, err := w.Store.CreateSession(ctx, u.ID, tokenHash, ttl)
	if err != nil {
		return c.Status(500).SendString("something went wrong")
	}
	w.Store.TouchLogin(ctx, u.ID)
	_ = w.Store.Audit(ctx, u.InstitutionID, u.ID, u.Username, "auth.login", "web, ip "+c.IP())
	c.Cookie(&fiber.Cookie{Name: cookieName, Value: token, Path: "/", Expires: exp, HTTPOnly: true, SameSite: "Lax", Secure: secure(c)})
	return c.Redirect(next)
}

func (w *Web) logout(c *fiber.Ctx) error {
	if tok := c.Cookies(cookieName); tok != "" {
		_ = w.Store.DeleteSession(c.UserContext(), auth.HashToken(tok))
	}
	c.Cookie(&fiber.Cookie{Name: cookieName, Value: "", Path: "/", Expires: time.Unix(0, 0), HTTPOnly: true, SameSite: "Lax"})
	return c.Redirect("/")
}

func itoa(i int64) string { return strconv.FormatInt(i, 10) }
