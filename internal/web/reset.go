package web

import (
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/mrmhthegreat/timetable-generator/internal/auth"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

const resetTTL = time.Hour

// Password reset asks are limited per address and per account, so the form cannot be used to flood someone's inbox.
var resetLimit = auth.NewLimiter(5, 15*time.Minute)

func (w *Web) resetOn() bool { return w.Mailer != nil && w.PublicURL != "" }

func (w *Web) forgotPage(c *fiber.Ctx, status int, notice, errMsg string) error {
	c.Status(status)
	return w.render(c, "forgot.html", Page{Plain: true, Notice: notice, Error: errMsg, CanReset: w.resetOn()})
}

// GET /forgot
func (w *Web) forgotForm(c *fiber.Ctx) error { return w.forgotPage(c, 200, "", "") }

// POST /forgot : always answers the same, so it cannot be used to find out who has an account.
func (w *Web) forgot(c *fiber.Ctx) error {
	if !w.resetOn() {
		return w.forgotPage(c, 200, "", "")
	}
	ctx := c.UserContext()
	id := strings.ToLower(strings.TrimSpace(c.FormValue("identifier")))
	ipKey := "rip:" + c.IP()
	if blocked, wait := resetLimit.Blocked(ipKey); blocked {
		return w.forgotPage(c, 429, "", "Too many requests. Please wait "+wait.Round(time.Second).String()+" and try again.")
	}
	resetLimit.Fail(ipKey)
	const answer = "If that account exists and has an email address, a reset link has been sent. It works once and expires in one hour."
	if id == "" || len(id) > 200 {
		return w.forgotPage(c, 200, answer, "")
	}

	var uid int64
	if u, _, err := w.Store.UserByUsername(ctx, id); err == nil {
		uid = u.ID
	} else if strings.Contains(id, "@") {
		uid, _ = w.Store.UserIDByEmail(ctx, id)
	}
	if uid != 0 {
		acctKey := fmt.Sprintf("racct:%d", uid)
		if blocked, _ := resetLimit.Blocked(acctKey); !blocked {
			resetLimit.Fail(acctKey)
			if u, err := w.Store.GetUser(ctx, uid); err == nil && u.Active {
				if sec, err := w.Store.UserSecurity(ctx, uid); err == nil && sec.Email != "" {
					token, hash := auth.NewToken()
					if err := w.Store.CreateReset(ctx, uid, hash, resetTTL); err == nil {
						link := strings.TrimRight(w.PublicURL, "/") + "/reset?token=" + url.QueryEscape(token)
						body := "Someone asked to reset the password for the account \"" + u.Username + "\" on the timetable system.\n\n" +
							"To choose a new password, open this link within one hour:\n\n" + link + "\n\n" +
							"The link works once. If you did not ask for this, ignore this email: nothing changes."
						to := sec.Email
						go func() { // sent in the background so the answer takes the same time either way
							if err := w.Mailer.Send(to, "Reset your timetable password", body); err != nil {
								log.Printf("reset email failed: %v", err)
							}
						}()
						_ = w.Store.Audit(ctx, u.InstitutionID, u.ID, u.Username, "auth.reset_requested", "ip "+c.IP())
					}
				}
			}
		}
	}
	return w.forgotPage(c, 200, answer, "")
}

func (w *Web) resetPage(c *fiber.Ctx, status int, token, errMsg string) error {
	c.Status(status)
	return w.render(c, "reset.html", Page{Plain: true, Next: token, Error: errMsg})
}

// GET /reset?token=
func (w *Web) resetForm(c *fiber.Ctx) error {
	token := c.Query("token")
	if token == "" || !w.Store.ResetValid(c.UserContext(), auth.HashToken(token)) {
		return w.forgotPage(c, 400, "", "This link has expired or was already used. Ask for a new one.")
	}
	return w.resetPage(c, 200, token, "")
}

// POST /reset
func (w *Web) reset(c *fiber.Ctx) error {
	ctx := c.UserContext()
	token, pw, pw2 := c.FormValue("token"), c.FormValue("password"), c.FormValue("password2")
	if token == "" || !w.Store.ResetValid(ctx, auth.HashToken(token)) {
		return w.forgotPage(c, 400, "", "This link has expired or was already used. Ask for a new one.")
	}
	if pw != pw2 {
		return w.resetPage(c, 400, token, "The two passwords are not the same.")
	}
	hash, err := auth.HashPassword(pw) // checked first, so a too-short password does not use the link up
	if err != nil {
		return w.resetPage(c, 400, token, "Choose a password of 8 to 72 characters.")
	}
	uid, err := w.Store.ConsumeReset(ctx, auth.HashToken(token))
	if err != nil {
		return w.forgotPage(c, 400, "", "This link has expired or was already used. Ask for a new one.")
	}
	if err := w.Store.UpdateUser(ctx, 0, uid, store.UserChange{PasswordHash: &hash}); err != nil { // also signs the person out everywhere
		if errors.Is(err, store.ErrNotFound) {
			return w.forgotPage(c, 400, "", "This account no longer exists.")
		}
		return c.Status(500).SendString("something went wrong")
	}
	if u, err := w.Store.GetUser(ctx, uid); err == nil {
		w.Throttle.User.Reset("u:" + u.Username)
		_ = w.Store.Audit(ctx, u.InstitutionID, u.ID, u.Username, "auth.password_reset", "by email link, ip "+c.IP())
	}
	return c.Redirect("/login?reset=1")
}
