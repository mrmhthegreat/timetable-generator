package web

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

// Every page must render with empty data and with a signed-in person. A
// template that names a field that does not exist fails here, not in front of a user.
func TestPagesRender(t *testing.T) {
	admin := &store.User{Username: "ali", DisplayName: "Ali", Role: store.RoleAdmin}
	cases := []struct {
		name string
		data any
		want string
	}{
		{"index.html", Page{}, "Institutions"},
		{"index.html", Page{User: admin}, "Sign out"},
		{"login.html", Page{Plain: true}, "Sign in"},
		{"forgot.html", Page{Plain: true, CanReset: true}, "Forgot your password?"},
		{"reset.html", Page{Plain: true, Next: "abc"}, "Choose a new password"},
		{"login.html", Page{Plain: true, Error: "Wrong username or password."}, "Wrong username or password."},
		{"institution.html", Page{User: admin}, "View a timetable"},
		{"substitutes.html", Page{User: admin}, "Substitute teachers"},
		{"admin.html", AdminPage{User: admin, AI: &adminAIState{}, Version: "test", Dialect: "sqlite"}, "Administration"},
	}
	for _, tc := range cases {
		var buf bytes.Buffer
		if err := tpl.ExecuteTemplate(&buf, tc.name, tc.data); err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if !strings.Contains(buf.String(), tc.want) {
			t.Errorf("%s: output does not contain %q", tc.name, tc.want)
		}
	}
}

// Every page renders in every language, and the right-to-left languages say so.
func TestPagesRenderInEveryLanguage(t *testing.T) {
	admin := &store.User{Username: "ali", Role: store.RoleAdmin}
	for _, l := range Languages {
		var buf bytes.Buffer
		if err := tpls[l.Code].ExecuteTemplate(&buf, "login.html", Page{Plain: true}); err != nil {
			t.Fatalf("%s: %v", l.Code, err)
		}
		if !strings.Contains(buf.String(), `dir="`+l.Dir+`"`) {
			t.Errorf("%s: the page should have dir=%q", l.Code, l.Dir)
		}
		for _, name := range []string{"index.html", "institution.html", "substitutes.html", "forgot.html", "reset.html"} {
			buf.Reset()
			if err := tpls[l.Code].ExecuteTemplate(&buf, name, Page{User: admin}); err != nil {
				t.Errorf("%s/%s: %v", l.Code, name, err)
			}
		}
		buf.Reset()
		if err := tpls[l.Code].ExecuteTemplate(&buf, "admin.html", AdminPage{User: admin, AI: &adminAIState{}}); err != nil {
			t.Errorf("%s/admin.html: %v", l.Code, err)
		}
	}
}

// A phrase added to a template without a translation would silently stay English: catch it here.
func TestEveryPhraseIsTranslated(t *testing.T) {
	re := regexp.MustCompile(`\{\{t "((?:[^"\\]|\\.)*)"\}\}`)
	skip := map[string]bool{"API": true, "GitHub": true, "JSON API": true}
	files, _ := tplFS.ReadDir("templates")
	for _, f := range files {
		raw, _ := tplFS.ReadFile("templates/" + f.Name())
		for _, m := range re.FindAllStringSubmatch(string(raw), -1) {
			key := strings.ReplaceAll(strings.ReplaceAll(m[1], `\"`, `"`), `\\`, `\`)
			if skip[key] {
				continue
			}
			for _, code := range []string{"ur", "ar"} {
				if _, ok := dict[code][key]; !ok {
					t.Errorf("%s: no %s translation for %q", f.Name(), code, key)
				}
			}
		}
	}
}
