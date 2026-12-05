<div align="center">

# Timetable Generator

**Clash-free weekly timetables for schools, colleges and universities.**<br>
Free and open source. One program, a web interface, a JSON API.

[![CI](https://github.com/mrmhthegreat/timetable-generator/actions/workflows/ci.yml/badge.svg)](https://github.com/mrmhthegreat/timetable-generator/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/mrmhthegreat/timetable-generator?sort=semver)](https://github.com/mrmhthegreat/timetable-generator/releases/latest)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](./LICENSE)
[![Database](https://img.shields.io/badge/database-SQLite%20%7C%20PostgreSQL-336791)](./DEPLOY.md)

[**Website**](https://mrmhthegreat.github.io/timetable-generator/) ·
[**Documentation**](https://mrmhthegreat.github.io/timetable-generator/docs/) ·
[**Download**](https://github.com/mrmhthegreat/timetable-generator/releases/latest) ·
[**Report a bug**](https://github.com/mrmhthegreat/timetable-generator/issues/new/choose)

</div>

## Highlights

- **Generates and verifies.** A fast search places every session; an independent rule checker re-validates the result before it is saved. What did not fit is explained in plain language.
- **Many institutions, one install.** Each school, college or department has its own bell schedule, rules, people and API key.
- **Edit by drag and drop.** Move a session to a free period or pick any clash-free alternative. A clash is never allowed; a bent rule needs confirmation and is recorded.
- **PDF and Excel export**, one page or sheet per class, teacher or room.
- **Import from CSV or Excel (`.xlsx`)** with flexible column names, credit-hour conversion and a dry-run mode.
- **Locks.** Restrict the site, or just administrators, by IP range, country or city; require a sign-in on every page. See [Locking it down](./docs/locking-down.md).
- **Teachers in two institutions** are never double booked: give both records the same `person_key`; approving a clashing timetable is refused.
- **Urdu and Arabic**: the interface (right to left) and PDF export with correct letter joining.
- **Undo** for hand edits, **substitute teacher** suggestions, and **freezing** an institution for the term.
- **Two-factor sign-in** (authenticator app) and **password reset by email**.
- **Roles, audit trail and lockout** built in. Optional local AI helper through Ollama that advises and never decides.

## Quick start

Download the program for your system from the [latest release](https://github.com/mrmhthegreat/timetable-generator/releases/latest) (Linux, macOS, Windows; amd64 and arm64), then:

```bash
./timetable                                          # http://localhost:8080
./timetable create-user -username you -role admin    # closes the open API
```

Or with Docker:

```bash
docker run -p 8080:8080 -v timetable-data:/data \
  -e ADMIN_USER=admin -e ADMIN_PASSWORD='choose-a-long-one' \
  ghcr.io/mrmhthegreat/timetable-generator:latest
```

Or from source (needs [Go](https://go.dev/dl/)):

```bash
git clone https://github.com/mrmhthegreat/timetable-generator.git
cd timetable-generator
go run ./cmd/timetable
./examples/demo.sh        # second terminal: builds a school and a university department, generates both
```

Sign in at `/login`, then open `/admin`. Step-by-step: [Getting started](./docs/getting-started.md).

## Documentation

| Guide | What it covers |
|---|---|
| [Getting started](./docs/getting-started.md) | install, first administrator, first timetable |
| [Concepts](./docs/concepts.md) | institutions, rules, profiles, generating, hand-editing, exports, AI |
| [Importing data](./docs/importing.md) | CSV and Excel import, column mapping, credit hours |
| [Locking it down](./docs/locking-down.md) | IP, country and city rules, administrator allow-list, sign-in everywhere, proxies and Cloudflare |
| [Users and roles](./docs/users-and-roles.md) | roles, API keys, two-factor sign-in, password reset, security measures |
| [Languages](./docs/languages.md) | Urdu and Arabic interface, right-to-left PDFs, fonts |
| [API reference](./docs/api.md) | endpoints and pages |
| [Deployment](./DEPLOY.md) | SQLite vs PostgreSQL, environment, systemd, HTTPS, Docker hardening, backups |
| [Architecture](./ARCHITECTURE.md) | layers, naming rules, where each kind of change belongs |
| [Limitations](./docs/limitations.md) | what is not done yet |
| [Contributing](./CONTRIBUTING.md) · [Security](./SECURITY.md) · [Code of Conduct](./CODE_OF_CONDUCT.md) | for contributors |

The same pages are published at <https://mrmhthegreat.github.io/timetable-generator/docs/>.

## Configuration

| Variable | Default | Purpose |
|---|---|---|
| `DATABASE_URL` | `sqlite:timetable.db` | `sqlite:path` or `postgres://user:pass@host:5432/db?sslmode=disable` |
| `PORT` | `8080` | HTTP port |
| `ADMIN_KEY` | none | key for scripts using the JSON API. Empty with no users means the API is **open** |
| `ADMIN_USER`, `ADMIN_PASSWORD` | none | create the first administrator at start-up if it does not exist |
| `SESSION_HOURS` | `12` | how long a login lasts |
| `REQUIRE_LOGIN` | off | `true`: every page needs a sign-in |
| `ADMIN_ALLOW_IPS` | none | administrator powers only from these addresses or ranges |
| `ALLOW_COUNTRIES`, `ALLOW_CITIES`, `GEOIP_DB` | none | country and city rules (GeoLite2 database file) |
| `PROXY_HEADER`, `TRUSTED_PROXIES` | none | real client address behind a reverse proxy or CDN |
| `RATE_LIMIT` | `300` | requests per minute per address (`0` = off) |
| `TLS_CERT`, `TLS_KEY`, `FORCE_HTTPS` | none | HTTPS directly, or redirect to it behind a proxy |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_USER`, `SMTP_PASS`, `SMTP_FROM`, `PUBLIC_URL` | none | password reset by email |
| `PDF_FONT_REGULAR`, `PDF_FONT_BOLD` | bundled | a font with every Urdu/Arabic letter for PDFs |
| `AI_PROVIDER`, `OLLAMA_URL`, `OLLAMA_MODEL` | off | optional [AI helper](./docs/concepts.md#ai-helper-optional) |

Put it behind HTTPS if it leaves your own network. See [DEPLOY.md](./DEPLOY.md).

## Project layout

```
cmd/timetable        the program: server, create-user, version
internal/scheduler   the engine: rules, solver, checker, pre-check (no database, no HTTP)
internal/store       database/sql layer: SQLite + PostgreSQL, embedded schema
internal/service     presets, generator, hand-editing, importers, export assembly
internal/netlock     IP / country / city rules and the GeoIP reader (no dependencies)
internal/auth        passwords, tokens, roles, login throttle, two-factor codes
internal/mail        SMTP sender for reset links
internal/grid        the weekly-table model shared by pages, PDF and Excel
internal/export      PDF and Excel writers
internal/ai          Ollama client
internal/api         JSON API under /api
internal/web         HTML pages: login, institutions, timetable grid, editing, /admin
internal/server      wires everything into one Fiber app
site/                the GitHub Pages website (landing page and docs builder)
docs/                documentation source
```

`go test ./...` runs everything on SQLite; `make pg && make test-pg` repeats the database, service and API tests on PostgreSQL. CI also builds and tests with the pure-Go SQLite driver and cross-compiles for Linux, macOS and Windows.

## Releasing

Releases are automatic. Every push to `main` that changes the program is tested, tagged with the next version and published. Docs-only and website-only changes do not trigger one.

The version comes from your commit messages: `feat: ...` raises the minor number, `feat!: ...` or `BREAKING CHANGE` raises the major number, and anything else raises the patch number. The first release is `v1.0.0`. Add `[skip release]` to a commit message to skip a release, or run the workflow by hand from the Actions tab to choose the bump.

[`release.yml`](./.github/workflows/release.yml) then runs [GoReleaser](./.goreleaser.yaml), which publishes binaries for Linux, macOS and Windows (amd64 and arm64) with `checksums.txt` and release notes, and pushes a multi-architecture Docker image to `ghcr.io/mrmhthegreat/timetable-generator`. Each binary is a single file: the HTML templates, fonts and database schema are compiled in. The website redeploys from [`pages.yml`](./.github/workflows/pages.yml) (one-time setup: *Settings, Pages, Source: GitHub Actions*).

## Limitations

Two-factor setup is command-line only and has no recovery codes; PDF vowel marks are omitted; city and country locks depend on approximate IP location. Everything that is partial is listed in [docs/limitations.md](./docs/limitations.md). Details and workarounds: [docs/limitations.md](./docs/limitations.md).

## Licence

[MIT](./LICENSE). Third-party assets and dependency licences: [NOTICE](./NOTICE).
