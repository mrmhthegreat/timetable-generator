# Locking it down

By default, timetable pages are public, like a notice board, and anyone who can reach the server can try to sign in. This page shows how to restrict that, from simple to strict. All locks are **environment variables**, never web settings, so if you lock yourself out you can always fix it by editing the server's environment and restarting.

## 1. Make every page need a sign-in

```bash
REQUIRE_LOGIN=true
```

Nobody sees any institution or timetable without an account, whatever each institution's `public_pages` setting says. `/health` stays open for monitoring.

## 2. Limit administrators to known networks

```bash
ADMIN_ALLOW_IPS=203.0.113.0/24,198.51.100.7
```

Administrator powers (the `admin` role and `ADMIN_KEY`) only work from these addresses. An administrator who signs in from anywhere else is refused, and the attempt is written to the audit trail as `auth.admin_blocked`. Owners, editors and viewers are not affected, so the people who use the timetables daily are never locked out by an admin rule. This is the strongest lock here: use it whenever your administrators have fixed addresses (an office, a VPN or Tailscale).

## 3. Limit by country or city

Country and city are worked out from the visitor's IP address with a MaxMind GeoLite2 database file. The application contains the reader but not the data, because MaxMind's licence requires you to download it yourself.

1. Create a free account at MaxMind and download **GeoLite2-City.mmdb** (or **GeoLite2-Country.mmdb** if you only need countries).
2. Put the file on the server and point to it:

```bash
GEOIP_DB=/etc/timetable/GeoLite2-City.mmdb

# the whole site, only these countries / cities
ALLOW_COUNTRIES=PK,AE
ALLOW_CITIES=Abbottabad,Islamabad
# or block some countries
DENY_COUNTRIES=XX,YY

# administrators only from this country or city (stricter than the site)
ADMIN_ALLOW_COUNTRIES=PK
ADMIN_ALLOW_CITIES=Abbottabad
```

Country codes are the two-letter ISO codes. City names are the English names in the database. Update the database file now and then (MaxMind refreshes it weekly); restart to load a new file.

**If the location cannot be found, an allow-list refuses the visitor.** A block-list lets them through.

## 4. Behind a reverse proxy or Cloudflare

Behind Caddy, nginx or a CDN, every request seems to come from the proxy. Tell the application where the real address is, and which proxies it may believe:

```bash
PROXY_HEADER=X-Forwarded-For        # Cloudflare: CF-Connecting-IP
TRUSTED_PROXIES=10.0.0.5            # your proxy's address(es); for Cloudflare, its published ranges
```

The program refuses to start with `PROXY_HEADER` and no `TRUSTED_PROXIES`, because otherwise anyone could fake their address and walk through every IP rule.

Behind Cloudflare you can skip the database for countries, since Cloudflare adds the country itself:

```bash
COUNTRY_HEADER=CF-IPCountry
PROXY_HEADER=CF-Connecting-IP
TRUSTED_PROXIES=<Cloudflare ranges>
ALLOW_COUNTRIES=PK
```

Cities still need `GEOIP_DB`.

## 5. HTTPS

Always serve it over HTTPS once it leaves your own network. Two ways:

```bash
# built in: your own certificate
TLS_CERT=/etc/ssl/timetable.crt
TLS_KEY=/etc/ssl/timetable.key

# or behind Caddy / nginx / Cloudflare, which handle the certificate:
FORCE_HTTPS=true        # redirects http to https (uses X-Forwarded-Proto behind a proxy)
```

With either, the sign-in cookie is marked `Secure` and browsers are told to use HTTPS only (HSTS). For automatic free certificates, the easiest route is Caddy in front of the program.

## 6. Two-factor sign-in and freezing

- `timetable 2fa-enable -username you` adds a code from an authenticator app to that person's sign-in (see [Users and roles](users-and-roles.html)). Do it for every administrator.
- `PATCH /institutions/:id {"locked": true}` freezes an institution so nothing can change until an owner unfreezes it (see [Concepts](concepts.html)).

## 7. Block or allow addresses for the whole site

```bash
SITE_ALLOW_IPS=203.0.113.0/24      # only these may reach the site at all (a private school network)
SITE_DENY_IPS=192.0.2.44           # keep one address out
```

## Reference

| Variable | Meaning |
|---|---|
| `REQUIRE_LOGIN` | `true`: every page needs a sign-in |
| `SITE_ALLOW_IPS`, `SITE_DENY_IPS` | addresses or ranges (`203.0.113.7`, `10.0.0.0/8`, IPv6 too) for the whole site |
| `ALLOW_COUNTRIES`, `DENY_COUNTRIES` | ISO country codes for the whole site |
| `ALLOW_CITIES` | city names for the whole site (needs `GEOIP_DB`) |
| `ADMIN_ALLOW_IPS`, `ADMIN_ALLOW_COUNTRIES`, `ADMIN_ALLOW_CITIES` | the same, but only for administrator powers |
| `GEOIP_DB` | path to a GeoLite2 `.mmdb` file |
| `COUNTRY_HEADER` | header with the country from a trusted CDN, e.g. `CF-IPCountry` |
| `PROXY_HEADER`, `TRUSTED_PROXIES` | where the real client address is, and which proxies to believe |
| `RATE_LIMIT` | most requests per minute per address (default 300, `0` turns it off) |
| `HOST` | address to listen on, e.g. `127.0.0.1` |
| `TLS_CERT`, `TLS_KEY` | serve HTTPS directly |
| `FORCE_HTTPS` | `true`: redirect http to https and mark cookies Secure |

The start-up log prints a summary of the rules in force (never secrets). A blocked request is logged as `netlock: blocked ... from <address>: <reason>`.

## What is on without any setting

- While the API is still open (no `ADMIN_KEY` and no users), the server listens on `127.0.0.1` only, so nobody else on the network can reach it. Create the first administrator and restart to open it up.
- Security headers on every response: a strict Content-Security-Policy, no framing, no content sniffing, HSTS over HTTPS.
- A rate limit of 300 requests per minute per address, plus the sign-in lockout (five wrong passwords lock an account for 15 minutes).
- Passwords are hashed with bcrypt; login tokens are stored only as hashes; forms carry CSRF tokens.

## Honest limits

- **IP location is approximate.** Country is usually right; city often is not, especially on mobile networks. A VPN or proxy defeats any location rule. Treat country and city as a fence against casual access and use IP allow-lists (or a VPN such as Tailscale, or Cloudflare Access) for real protection.
- The admin lock covers the `admin` role and `ADMIN_KEY`. An institution's own API key and its owners keep working from anywhere unless the site-wide rules block them.
- Two-factor codes protect against a stolen password, not against someone who controls the person's phone.
- Always run it behind HTTPS when it leaves your own network.
