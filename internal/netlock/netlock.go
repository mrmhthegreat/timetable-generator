// Package netlock decides, from where a request comes, whether it may use the
// site at all and whether it may use administrator powers.
//
// Everything is configured with environment variables, never in the web
// interface, so a locked-out administrator can always fix it by editing the
// server's environment and restarting. Country and city come from a MaxMind
// database file (GEOIP_DB) or, behind Cloudflare, from its country header.
package netlock

import (
	"fmt"
	"net/netip"
	"os"
	"strings"

	"github.com/gofiber/fiber/v2"
)

// Rules is one set of conditions. An empty list means "no restriction of that kind".
type Rules struct {
	AllowIPs       []netip.Prefix
	DenyIPs        []netip.Prefix
	AllowCountries map[string]bool // ISO codes, upper case
	DenyCountries  map[string]bool
	AllowCities    map[string]bool // lower case English names
}

func (r Rules) needsGeo() bool {
	return len(r.AllowCountries) > 0 || len(r.DenyCountries) > 0 || len(r.AllowCities) > 0
}

func (r Rules) empty() bool {
	return len(r.AllowIPs) == 0 && len(r.DenyIPs) == 0 && !r.needsGeo()
}

// Policy holds the rules for the whole site and the stricter ones for administrators.
type Policy struct {
	Site  Rules
	Admin Rules
	Geo   *GeoDB
	// CountryHeader names a header a trusted CDN adds, e.g. CF-IPCountry.
	// Only believed when the request came through a trusted proxy.
	CountryHeader string
}

// Enabled reports whether any rule is set.
func (p *Policy) Enabled() bool { return p != nil && (!p.Site.empty() || !p.Admin.empty()) }

// Describe is a one-line summary for the start-up log (never secrets).
func (p *Policy) Describe() string {
	if !p.Enabled() {
		return "no network restrictions"
	}
	var parts []string
	add := func(name string, r Rules) {
		if r.empty() {
			return
		}
		parts = append(parts, fmt.Sprintf("%s: %d allowed ranges, %d blocked ranges, %d allowed countries, %d blocked countries, %d allowed cities",
			name, len(r.AllowIPs), len(r.DenyIPs), len(r.AllowCountries), len(r.DenyCountries), len(r.AllowCities)))
	}
	add("site", p.Site)
	add("administrators", p.Admin)
	return strings.Join(parts, "; ")
}

func parsePrefixes(list string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, f := range split(list) {
		if strings.Contains(f, "/") {
			p, err := netip.ParsePrefix(f)
			if err != nil {
				return nil, fmt.Errorf("%q is not a valid IP range (use 203.0.113.0/24 or 203.0.113.7)", f)
			}
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(f)
		if err != nil {
			return nil, fmt.Errorf("%q is not a valid IP address or range", f)
		}
		a = a.Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out, nil
}

func split(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' }) {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

func set(list string, upper bool) map[string]bool {
	m := map[string]bool{}
	for _, f := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ';' }) {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if upper {
			f = strings.ToUpper(f)
		} else {
			f = strings.ToLower(f)
		}
		m[f] = true
	}
	return m
}

// FromEnv builds the policy from the environment:
//
//	SITE_ALLOW_IPS, SITE_DENY_IPS            who may reach the site at all
//	ALLOW_COUNTRIES, DENY_COUNTRIES          ISO codes such as PK,GB
//	ALLOW_CITIES                             English city names
//	ADMIN_ALLOW_IPS                          where administrators may act from
//	ADMIN_ALLOW_COUNTRIES, ADMIN_ALLOW_CITIES
//	GEOIP_DB                                 path to GeoLite2-City.mmdb or GeoLite2-Country.mmdb
//	COUNTRY_HEADER                           e.g. CF-IPCountry (behind Cloudflare)
func FromEnv() (*Policy, error) {
	p := &Policy{CountryHeader: strings.TrimSpace(os.Getenv("COUNTRY_HEADER"))}
	var err error
	if p.Site.AllowIPs, err = parsePrefixes(os.Getenv("SITE_ALLOW_IPS")); err != nil {
		return nil, fmt.Errorf("SITE_ALLOW_IPS: %w", err)
	}
	if p.Site.DenyIPs, err = parsePrefixes(os.Getenv("SITE_DENY_IPS")); err != nil {
		return nil, fmt.Errorf("SITE_DENY_IPS: %w", err)
	}
	if p.Admin.AllowIPs, err = parsePrefixes(os.Getenv("ADMIN_ALLOW_IPS")); err != nil {
		return nil, fmt.Errorf("ADMIN_ALLOW_IPS: %w", err)
	}
	p.Site.AllowCountries = set(os.Getenv("ALLOW_COUNTRIES"), true)
	p.Site.DenyCountries = set(os.Getenv("DENY_COUNTRIES"), true)
	p.Site.AllowCities = set(os.Getenv("ALLOW_CITIES"), false)
	p.Admin.AllowCountries = set(os.Getenv("ADMIN_ALLOW_COUNTRIES"), true)
	p.Admin.AllowCities = set(os.Getenv("ADMIN_ALLOW_CITIES"), false)

	if path := strings.TrimSpace(os.Getenv("GEOIP_DB")); path != "" {
		if p.Geo, err = OpenGeoDB(path); err != nil {
			return nil, fmt.Errorf("GEOIP_DB %s: %w", path, err)
		}
	}
	if (p.Site.needsGeo() || p.Admin.needsGeo()) && p.Geo == nil && p.CountryHeader == "" {
		return nil, fmt.Errorf("country or city rules need GEOIP_DB (a GeoLite2 .mmdb file) or COUNTRY_HEADER (for example CF-IPCountry behind Cloudflare)")
	}
	if (len(p.Site.AllowCities) > 0 || len(p.Admin.AllowCities) > 0) && p.Geo == nil {
		return nil, fmt.Errorf("city rules need GEOIP_DB pointing at GeoLite2-City.mmdb: a country header cannot tell the city")
	}
	return p, nil
}

func inAny(a netip.Addr, list []netip.Prefix) bool {
	for _, p := range list {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// place finds the country and city of the request.
func (p *Policy) place(c *fiber.Ctx, a netip.Addr) Place {
	var pl Place
	if p.Geo != nil {
		pl = p.Geo.Lookup(a)
	}
	if pl.Country == "" && p.CountryHeader != "" && c.IsProxyTrusted() {
		if h := strings.ToUpper(strings.TrimSpace(c.Get(p.CountryHeader))); len(h) == 2 && h != "XX" && h != "T1" {
			pl.Country = h
		}
	}
	return pl
}

// check applies one rule set. The reason is for the log only, never shown to the visitor.
func (p *Policy) check(r Rules, c *fiber.Ctx) (bool, string) {
	if r.empty() {
		return true, ""
	}
	a, err := netip.ParseAddr(c.IP())
	if err != nil {
		return false, "unreadable address"
	}
	a = a.Unmap()
	if inAny(a, r.DenyIPs) {
		return false, "address is blocked"
	}
	if len(r.AllowIPs) > 0 && !inAny(a, r.AllowIPs) {
		return false, "address is not on the allow list"
	}
	if r.needsGeo() {
		pl := p.place(c, a)
		if r.DenyCountries[pl.Country] {
			return false, "country " + pl.Country + " is blocked"
		}
		if len(r.AllowCountries) > 0 && !r.AllowCountries[pl.Country] {
			return false, "country " + orUnknown(pl.Country) + " is not allowed"
		}
		if len(r.AllowCities) > 0 && !r.AllowCities[strings.ToLower(pl.City)] {
			return false, "city " + orUnknown(pl.City) + " is not allowed"
		}
	}
	return true, ""
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

// AdminOK reports whether this request may use administrator powers
// (it must also pass the site-wide rules, which the Site middleware enforces).
func (p *Policy) AdminOK(c *fiber.Ctx) bool {
	if p == nil {
		return true
	}
	ok, reason := p.check(p.Admin, c)
	if !ok {
		logf("administrator access refused for %s: %s", c.IP(), reason)
	}
	return ok
}

// SiteGate is middleware that refuses requests that break the site-wide rules.
// /health stays reachable so a load balancer or Docker can still check the process.
func (p *Policy) SiteGate() fiber.Handler {
	return func(c *fiber.Ctx) error {
		if p == nil || c.Path() == "/health" {
			return c.Next()
		}
		if ok, reason := p.check(p.Site, c); !ok {
			logf("blocked %s %s from %s: %s", c.Method(), c.Path(), c.IP(), reason)
			return c.Status(fiber.StatusForbidden).SendString("Access from your network or location is not allowed.")
		}
		return c.Next()
	}
}
