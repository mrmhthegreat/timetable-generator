package web

import (
	"embed"
	"encoding/json"
	"html/template"
	"strings"

	"github.com/gofiber/fiber/v2"
)

// The interface speaks English, Urdu and Arabic. Every visible phrase in a
// template is written {{t "English text"}}; the other languages are plain JSON
// files (lang/ur.json, lang/ar.json) mapping that English text to its
// translation, so adding a language or fixing a word needs no Go code. A phrase
// with no translation is shown in English. Urdu and Arabic pages are laid out right to left.

//go:embed lang/*.json
var langFS embed.FS

// Lang is one interface language.
type Lang struct{ Code, Name, Dir string }

// Languages lists the interface languages; the first is the default.
var Languages = []Lang{{"en", "English", "ltr"}, {"ur", "اردو", "rtl"}, {"ar", "العربية", "rtl"}}

var (
	dict = map[string]map[string]string{}
	tpls = map[string]*template.Template{} // one parsed set of pages per language
	tpl  *template.Template                // the English set
)

func init() {
	for _, l := range Languages {
		if l.Code != "en" {
			raw, err := langFS.ReadFile("lang/" + l.Code + ".json")
			if err != nil {
				panic("missing translation file for " + l.Code + ": " + err.Error())
			}
			m := map[string]string{}
			if err := json.Unmarshal(raw, &m); err != nil {
				panic("bad translation file " + l.Code + ".json: " + err.Error())
			}
			dict[l.Code] = m
		}
		code, dir := l.Code, l.Dir
		funcs := template.FuncMap{
			"join": strings.Join,
			"t": func(s string) string {
				if v, ok := dict[code][s]; ok {
					return v
				}
				return s
			},
			"lang":     func() string { return code },
			"dir":      func() string { return dir },
			"langList": func() []Lang { return Languages },
		}
		tpls[code] = template.Must(template.New("").Funcs(funcs).ParseFS(tplFS, "templates/*.html"))
	}
	tpl = tpls["en"]
}

func isLang(code string) bool {
	for _, l := range Languages {
		if l.Code == code {
			return true
		}
	}
	return false
}

// langFor picks the language: the person's choice (a cookie), else what the browser asks for, else English.
func langFor(c *fiber.Ctx) string {
	if v := c.Cookies("lang"); isLang(v) {
		return v
	}
	for _, part := range strings.Split(c.Get("Accept-Language"), ",") {
		tag := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
		if len(tag) >= 2 && isLang(tag[:2]) {
			return tag[:2]
		}
	}
	return Languages[0].Code
}

// GET /lang/:code?next=/where/you/were : remember the language and go back
func (w *Web) setLang(c *fiber.Ctx) error {
	if code := c.Params("code"); isLang(code) {
		c.Cookie(&fiber.Cookie{Name: "lang", Value: code, Path: "/", MaxAge: 365 * 24 * 3600, SameSite: "Lax", Secure: secure(c)})
	}
	return c.Redirect(safeNext(c.Query("next", "/")))
}
