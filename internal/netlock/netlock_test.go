package netlock

import (
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/gofiber/fiber/v2"
)

// tinyDB builds the smallest valid MaxMind database: IPv4 addresses whose first
// bit is 0 are in Pakistan/Abbottabad, the rest are unknown.
func tinyDB() []byte {
	var b []byte
	b = append(b, 0, 0, 17, 0, 0, 1) // one node: left = data at offset 0, right = "no data"
	b = append(b, make([]byte, 16)...)
	str := func(s string) []byte { return append([]byte{0x40 | byte(len(s))}, s...) }
	cat := func(parts ...[]byte) []byte {
		var o []byte
		for _, p := range parts {
			o = append(o, p...)
		}
		return o
	}
	data := cat([]byte{0xE2},
		str("country"), []byte{0xE1}, str("iso_code"), str("PK"),
		str("city"), []byte{0xE1}, str("names"), []byte{0xE1}, str("en"), str("Abbottabad"))
	b = append(b, data...)
	b = append(b, metaMarker...)
	b = append(b, cat([]byte{0xE3},
		str("node_count"), []byte{0xC1, 1},
		str("record_size"), []byte{0xA1, 24},
		str("ip_version"), []byte{0xA1, 4})...)
	return b
}

func TestGeoLookup(t *testing.T) {
	g, err := parseGeoDB(tinyDB())
	if err != nil {
		t.Fatal(err)
	}
	if p := g.Lookup(netip.MustParseAddr("10.1.2.3")); p.Country != "PK" || p.City != "Abbottabad" {
		t.Fatalf("got %+v, want PK / Abbottabad", p)
	}
	if p := g.Lookup(netip.MustParseAddr("200.1.2.3")); p.Country != "" || p.City != "" {
		t.Fatalf("an address outside the database must give an empty place, got %+v", p)
	}
	if p := g.Lookup(netip.MustParseAddr("2001:db8::1")); p.Country != "" {
		t.Fatalf("an IPv4-only database cannot answer for IPv6, got %+v", p)
	}
}

func TestParsePrefixes(t *testing.T) {
	got, err := parsePrefixes("203.0.113.7, 10.0.0.0/8; 2001:db8::/32")
	if err != nil || len(got) != 3 {
		t.Fatalf("got %v, %v", got, err)
	}
	if !inAny(netip.MustParseAddr("203.0.113.7"), got) || inAny(netip.MustParseAddr("203.0.113.8"), got) {
		t.Fatal("a single address must match only itself")
	}
	if !inAny(netip.MustParseAddr("10.9.9.9"), got) {
		t.Fatal("10.9.9.9 is inside 10.0.0.0/8")
	}
	if _, err := parsePrefixes("not-an-ip"); err == nil {
		t.Fatal("garbage must be rejected")
	}
}

func status(t *testing.T, p *Policy, path string) int {
	t.Helper()
	app := fiber.New()
	app.Use(p.SiteGate())
	app.Get("/*", func(c *fiber.Ctx) error { return c.SendString("ok") })
	resp, err := app.Test(httptest.NewRequest("GET", path, nil))
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode
}

func TestSiteAllowList(t *testing.T) {
	// the test client connects from 0.0.0.0
	open, _ := parsePrefixes("0.0.0.0/32")
	other, _ := parsePrefixes("10.0.0.0/8")
	if got := status(t, &Policy{Site: Rules{AllowIPs: open}}, "/"); got != 200 {
		t.Errorf("an allowed address got %d", got)
	}
	if got := status(t, &Policy{Site: Rules{AllowIPs: other}}, "/"); got != 403 {
		t.Errorf("an address outside the allow list got %d, want 403", got)
	}
	if got := status(t, &Policy{Site: Rules{AllowIPs: other}}, "/health"); got != 200 {
		t.Errorf("/health must stay reachable, got %d", got)
	}
	if got := status(t, &Policy{Site: Rules{DenyIPs: open}}, "/"); got != 403 {
		t.Errorf("a blocked address got %d, want 403", got)
	}
}

func TestCountryRulesFailClosed(t *testing.T) {
	g, err := parseGeoDB(tinyDB())
	if err != nil {
		t.Fatal(err)
	}
	// 0.0.0.0 has first bit 0, so the tiny database says it is in PK
	allow := &Policy{Geo: g, Site: Rules{AllowCountries: map[string]bool{"PK": true}}}
	if got := status(t, allow, "/"); got != 200 {
		t.Errorf("PK is allowed but got %d", got)
	}
	deny := &Policy{Geo: g, Site: Rules{DenyCountries: map[string]bool{"PK": true}}}
	if got := status(t, deny, "/"); got != 403 {
		t.Errorf("PK is blocked but got %d", got)
	}
	city := &Policy{Geo: g, Site: Rules{AllowCities: map[string]bool{"lahore": true}}}
	if got := status(t, city, "/"); got != 403 {
		t.Errorf("a city that is not allowed got %d", got)
	}
	// no database and no header: an allow-list cannot be satisfied, so it must refuse
	none := &Policy{Site: Rules{AllowCountries: map[string]bool{"PK": true}}}
	if got := status(t, none, "/"); got != 403 {
		t.Errorf("an unknown country must be refused by an allow list, got %d", got)
	}
}
