# Contributing

Thanks for considering a contribution. This document explains how to set
up the project, run the tests, format the code, and send a change back.

The short version: **fork → branch → `go test ./...` → commit → pull
request**. The long version is below.

---

## 1. Project layout

```
cmd/timetable        the binary (server + create-user)
internal/scheduler   the engine: rules, solver, checker, pre-check, Advisor
internal/store       database/sql layer (SQLite + PostgreSQL), embedded schema
internal/service     presets, generator, hand-editing, CSV importer, exports
internal/auth        passwords, tokens, roles, login throttle
internal/grid        the weekly-grid model shared by pages, PDF and Excel
internal/export      PDF and Excel writers
internal/ai          Ollama client (the only AI provider today)
internal/api         JSON API under /api
internal/web         HTML pages, including /login and /admin
internal/server      wires everything into one Fiber app
examples/            demo CSV files and a shell script that builds a sample
```

`internal/...` packages are not importable from outside this module — the
public surface is the binary itself and the JSON API. If you are tempted
to import from another module, open an issue first so we can decide
whether something should become a public package.

For naming rules and architecture decisions, see
[ARCHITECTURE.md](./ARCHITECTURE.md).

---

## 2. Set up

Requirements:

- **the Go version in `go.mod`** (the project tracks the latest two stable Go
  releases; `go.mod` declares the minimum). Earlier 1.21 versions work
  but are not tested.
- **A C compiler (`gcc`)** on Linux and macOS if you want to use the
  SQLite driver (the default). Windows without a C compiler switches to
  a pure-Go SQLite driver automatically — run `go mod tidy` once.

```bash
git clone https://github.com/<your-fork>/timetable-generator.git
cd timetable-generator
go mod tidy                # downloads dependencies
go run ./cmd/timetable     # http://localhost:8080, uses ./timetable.db
```

Until you create the first user (or set `ADMIN_KEY`), the API is open to
anyone who can reach the port. That is convenient on your own computer
and not safe on a shared network.

```bash
# create the first administrator (closes the open API)
go run ./cmd/timetable create-user -username you -role admin
```

You now have an admin account. Sign in at
<http://localhost:8080/login>, or open `/admin` directly after signing
in.

---

## 3. Run the tests

The whole suite runs on SQLite (no extra setup):

```bash
go test ./...
```

Some packages also have tests against PostgreSQL — they run only when
`TEST_DATABASE_URL` is set, so they are skipped by default:

```bash
make pg        # starts a PostgreSQL 16 container via docker compose
make test-pg   # runs the store, service and API tests against it
```

The scheduler is tested with problems **built to be solvable**,
random problems checked by an independent rule checker, and the old
project's real data when `LEGACY_DB=/path/old.sqlite3` is set.

When you add a feature, add a test. New scheduler cases are best added
to `internal/scheduler/solver_test.go`; new store queries to
`internal/store/store_test.go`; new API routes to
`internal/server/server_test.go`; new page renderers to
`internal/server/server_test.go` (it boots the whole app).

---

## 4. Code style

- Run `gofmt -s -w .` before every commit. `go vet ./...` must be clean.
  CI re-runs both; a failing check blocks the PR.
- Match the surrounding style: short names for short scopes, full names
  for exported identifiers. Package-level types are `CamelCase`;
  unexported helpers are `lowerCamelCase`; constants are `CamelCase`
  like `RoleAdmin`. See `ARCHITECTURE.md` §Naming for the rules.
- Comments are full sentences that start with the identifier's name.
  Exported identifiers **must** have a doc comment; the
  `golint`/`revive` check enforces it.
- Errors are returned, not panicked, except in `cmd/...` startup where
  `log.Fatal` is acceptable for unrecoverable setup failures. Wrap with
  `%w` when adding context: `fmt.Errorf("read periods: %w", err)`.
- No `init()` functions except for embedding (`//go:embed`) and template
  parsing. Side effects on import are a bug.
- No new dependencies without justification. The bar is high: if a
  twenty-line helper avoids a dep, write the helper. Pull requests that
  add a dependency must say so in the PR description and explain why no
  smaller solution exists.

---

## 5. Commit messages

Use the conventional-commits style, prefixed with the package or area
that changed. Examples:

```
feat(web): add /admin dashboard with users and audit
fix(solver): respect max_group_consecutive on retake merges
docs(deploy): add Caddy reverse-proxy example
chore(deps): bump fiber/v2 to 2.52.5
```

Keep the first line under 72 characters. If the change needs context,
add a blank line and a paragraph. Reference issues as `#123` (no
`Fixes`/`Closes` keyword unless you have write access and intend to
auto-close on merge).

Sign-off: if your project requires a DCO sign-off, add
`Signed-off-by: Your Name <email>` to each commit. The default here is
**no DCO**; small commits from a single author do not need one.

---

## 6. Pull requests

1. Fork, branch from `main` (`git checkout -b feat/admin-tiles`).
2. Make the change. Keep branches small — a PR that touches more than
   ~600 lines or more than 4 packages will be asked to split.
3. Add tests. Add or update documentation (this `CONTRIBUTING.md`,
   `README.md`, `DEPLOY.md`, `ARCHITECTURE.md`, or doc comments).
4. `go test ./... && go vet ./... && gofmt -l .` should be clean.
5. Open the PR against `main`. Fill in the template (`.github/
   PULL_REQUEST_TEMPLATE.md`).
6. Be patient. Reviews can take a few days. If a reviewer asks for
   changes, push to the same branch — do not open a new PR.

PRs that change the public JSON API or the database schema must
document the migration in the PR description. Schema changes that would
break existing installs need a migration plan in `internal/store/
schema.go` (the project today uses `CREATE TABLE IF NOT EXISTS` plus
additive `ALTER TABLE`s; destructive migrations are not accepted
without coordination).

---

## 7. Reporting bugs and features

Open a [GitHub issue](https://github.com/mrmhthegreat/timetable-generator/issues/new/choose). The template asks for:

- What you did (exact command, request body, env vars without secrets).
- What you expected.
- What you got (status code, response body, log lines).
- Version (`git rev-parse --short HEAD` or release tag) and database.

For security issues, **do not open a public issue** — see
[SECURITY.md](./SECURITY.md) for private reporting.

---

## 8. Code of Conduct

Everyone who participates agrees to abide by the
[Contributor Covenant Code of Conduct](./CODE_OF_CONDUCT.md). Be kind,
be patient, assume good faith. Reported behaviour that violates the
CoC will be addressed; repeated violations lead to a ban.

---

## 9. Areas that especially need help

- **Real Ollama testing.** Today the AI client is tested against a fake
  Ollama server that follows its documented API. If you run a real
  model (`llama3.1`, `qwen2.5`, `mistral`...) and the hints/explanations
  look wrong, please share the run report so we can tune the prompts.
- **Pure-Go SQLite path.** `modernc.org/sqlite` (used when CGO is off)
  could not be compiled in the original build environment. If you use
  it on Windows without gcc, please report whether the tests pass.
- **Drag-and-drop editing on the web.** The edit screen is click-based
  today; everything is also in the API. A drag-and-drop front-end that
  talks to `POST .../runs/:id/edits` would be welcome.
- **Right-to-left PDF text.** Urdu/Arabic timetables do not shape
  correctly in the current PDF library. A solution that keeps the
  existing landscape A4 layout is welcome.

---

Thanks again — every issue, test, doc fix or PR makes the project better.
