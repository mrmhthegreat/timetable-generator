# Architecture

This document explains the project's structure, naming rules, and the
key design choices that a contributor needs to understand before
making a non-trivial change. The README has the user-facing overview;
this is the developer-facing one.

---

## Layers

The code is layered so that the engine knows nothing about HTTP or the
database, the store knows nothing about HTTP, and the HTTP layer knows
nothing about how the solver works internally.

```
┌──────────────────────────────────────────────────────────────┐
│ cmd/timetable          (binary; flag parsing, wiring, exit)    │
├──────────────────────────────────────────────────────────────┤
│ internal/server        (Fiber app + middleware + route table)  │
│   ├ internal/api       (JSON handlers, thin: parse→call→JSON)   │
│   └ internal/web       (HTML pages + login + /admin dashboard) │
├──────────────────────────────────────────────────────────────┤
│ internal/service       (presets, generator, CSV, edits, export)│
│   └ internal/scheduler (the engine: rules, solver, checker)    │
├──────────────────────────────────────────────────────────────┤
│ internal/store         (database/sql, schema, migrations)      │
│   ├ internal/auth      (bcrypt, tokens, roles, throttle)       │
│   ├ internal/grid      (the weekly-grid model)                 │
│   ├ internal/export    (PDF, Excel)                            │
│   └ internal/ai        (Ollama client — the only AI provider)  │
└──────────────────────────────────────────────────────────────┘
```

**The rule of thumb**: a change in a lower layer must not require a
change in a higher one. A scheduler fix does not touch the store; a
store optimisation does not touch the API. The reverse direction is
allowed and normal.

`scheduler` and `store` deliberately have no `*fiber.Ctx` imports.
If you find yourself reaching for one in either, stop — that work
belongs in `api` or `web`.

---

## Naming rules

These rules are enforced by code review and `go vet`; `gofmt -s`
handles the formatting.

### Packages

- One word, lowercase, no underscores: `store`, `scheduler`, `ai`.
- The package name matches the directory name exactly.
- Package names are nouns (the thing the package provides), never verbs
  (no `processing` or `helpers`).
- Avoid stutter: `store.Store` is acceptable (it is the type that
  represents the store); `users.User` is not, because the
  `users` package would stutter — those types live in `store`
  alongside other domain types.

### Files

- `lowercase.go`, no underscores except for `_test.go` and platform
  build tags (`driver_sqlite_cgo.go`, `driver_sqlite_pure.go`,
  `driver_pg.go`). The pattern is `<area>_<variant>.go`.
- One topic per file. `store/users.go` is users; `store/runs.go` is
  generation runs. If a file is over ~400 lines, look for a way to
  split it by topic.
- Test files sit next to the code: `users.go` + `users_test.go`. Test
  helpers that span files go in `store_test.go` (a single shared file
  per package, only when truly shared).
- New pages get a new file in `web/` named after the page
  (`admin.go` for `/admin`, `edit.go` for the edit screen). New
  templates live in `web/templates/` and match the file name.

### Types and functions

- Exported types are `CamelCase` and start with the domain noun when
  possible: `Institution`, `EntryView`, `RunTotals`.
- Exported functions are `CamelCase` verbs: `ListUsers`, `CreateRun`,
  `PickRun`. Unexported helpers are `lowerCamelCase` verbs: `joinDays`,
  `parseDays`, `safeNext`.
- Constants are `CamelCase` and grouped by domain with a comment:
  `RoleViewer`, `RoleEditor`, `RoleOwner`, `RoleAdmin`.
- Constructors are `NewX` returning `*X` (or `X`): `NewThrottle`,
  `New(...)`. The store opens via `store.Open(ctx, url)` because it
  returns an already-configured `*Store` rather than a fresh zero
  value.
- Interfaces are named after the behaviour, not the implementer:
  `Advisor` (not `OllamaLike`), `scanner` (not `RowScanner`).
- Errors are `ErrX` for sentinels (`ErrNotFound`, `ErrConflict`) and
  `XError` for typed errors with fields (`PrecheckError`,
  `EditRejected`).

### Test naming

- `Test<Subject><Condition>`: `TestSolverFitsLabGaps`,
  `TestLoginThrottlesAfterFiveFails`, `TestPrivatePagesNeedLogin`.
- Helpers are `lowerCamelCase`: `newTestStore`, `webLogin`. The
  `server` package tests use a small `client` helper that wraps
  `httptest` + a cookie jar; reuse it instead of writing a new one.

### Database

- Tables and columns are `snake_case`: `institutions`,
  `working_days`, `active_profile`, `api_key_hash`.
- Booleans are named for the truth value: `is_break`, `is_lab`,
  `public_pages`, `active`. Avoid `is_not_X`.
- Foreign keys are `<table>_id`: `institution_id`, `lesson_id`,
  `run_id`. The one exception is `users.id`, which other tables
  reference as `user_id` (because the table is plural).
- Timestamps are stored as RFC3339 strings (`at`, `created_at`,
  `last_login`). The store has a single `now()` helper that returns
  UTC, so every timestamp is comparable.
- Schema changes are additive: `CREATE TABLE IF NOT EXISTS` for new
  tables, `ALTER TABLE ... ADD COLUMN` for new columns. Destructive
  migrations are not accepted on `main`; they go in a coordinated
  release with a documented migration path.

### HTTP

- HTML pages live at the root: `/`, `/i/:id`, `/admin`. The JSON API
  lives under `/api` (`/api/institutions/:id/...`).
- Path parameters are `:lowercase` (`:id`, `:runId`, `:entryId`).
  `:id` is always an institution id; for other ids the name says so
  (`:runId`, `:uid`).
- Query parameters are `lowercase_with_underscores`:
  `?type=group&id=1&profile=ramadan&dry_run=true`.
- JSON keys are `snake_case`: `institution_id`, `display_name`,
  `active_profile`. The struct tags in `store/models.go` are the
  source of truth.
- Status codes are the standard ones, with one extension: `422` is
  used for "the request makes sense but the rule it implies is
  violated" (a clash, a missing column, a pre-check failure). The
  body always has `{"error": "..."}` and, when relevant, `violations`
  and `can_force`.

### Templates (HTML)

- `base.html` defines `head` and `foot`. Every other page starts with
  `{{template "head" .}}` and ends with `{{template "foot"}}`.
- The login page sets `Plain: true` on its `Page` so `head` skips the
  top bar; every other page leaves it false.
- CSS lives inline in `base.html`. The first block (the `.tt` table
  styles) is **the timetable grid** — do not change those rules
  without good reason; the table design is what users like. The
  second block (top bar, tiles, sections, login) is the app shell and
  is fair game.
- Classes are `lowercase-hyphen` for CSS, `lowerCamelCase` for Go
  identifiers. The two never mix.

---

## The engine: `internal/scheduler`

`scheduler` is the only package that decides what is or is not a valid
timetable. It is intentionally pure: it takes a `Problem`
(teachers, classes, rooms, lessons, rules, unavailable times, pins)
and returns an `Assignment` (entries: lesson × day × start × room ×
teacher) plus a report of what did not fit.

The four entry points are:

| Function | Used for |
|---|---|
| `Precheck(p Problem) []Issue` | sanity-check before solving (room counts, teacher counts, etc.) |
| `Solve(ctx, p Problem, opts) (Assignment, Report)` | the main solver: greedy + repair, parallel workers |
| `Check(p, a Assignment) []Violation` | independent rule checker; runs before save and on demand via `/validate` |
| `Alternatives(p, a, entryID) []Alt` | every place one session can move without a clash (used by hand-editing) |

The `Advisor` interface (`Hints`, `Explain`, `MapColumns`) is the only
extension point for an AI. The default implementation in `internal/ai`
talks to Ollama; a different provider implements the same interface
and is wired in `cmd/timetable/main.go`.

---

## The store: `internal/store`

`store.Store` wraps `*database/sql.DB` and exposes one method per
domain operation. Methods are named after the operation, not the
verb:

- `ListX(ctx, filter) ([]X, error)` — read many
- `GetX(ctx, id) (X, error)` — read one (returns `ErrNotFound`)
- `CreateX(ctx, x X, ...) (X, error)` — write one, returns the row
  with its new id
- `UpdateX(ctx, ...) error` — write one (returns `ErrNotFound` if
  missing)
- `DeleteX(ctx, ...) error` — remove one
- `CountX(ctx) (XTotals, error)` — aggregate counts (used by `/admin`)

Two driver files switch on the `DATABASE_URL` scheme:
`driver_sqlite_cgo.go` (CGO sqlite3, default on Linux/macOS),
`driver_sqlite_pure.go` (modernc.org/sqlite, used when CGO is off),
`driver_pg.go` (lib/pq for PostgreSQL). Each registers its driver in an
`init()` and the public `store.Open` picks one based on the URL
scheme. **No other `init()` functions exist in the project** — keep
it that way.

Transactions go through `store.tx(ctx, func(c conn) error {...})`.
The `c conn` argument is the same interface the methods use, so
multi-step operations (e.g. `FinishRun`, `SetPeriods`) compose
cleanly.

---

## The API: `internal/api`

Each handler is short: parse the body, call the store or service,
return JSON or a typed error. The error mapper `fail(c, err)` turns
typed errors into the right status code and JSON shape:

| Error type | Status | Extra fields |
|---|---|---|
| `badRequest` | 400 | `{"error": "..."}` |
| `store.InvalidError` | 400 | `{"error": "..."}` |
| `store.ErrNotFound` | 404 | `{"error": "not found (or it belongs to another institution)"}` |
| `store.ErrConflict` | 409 | `{"error": "that already exists"}` |
| `auth.ErrPassword` | 400 | `{"error": "..."}` |
| `service.PrecheckError` | 422 | `{"error": "...", "issues": [...], "hint": "..."}` |
| `service.MissingColumnsError` | 422 | `{"error": "...", "missing": [...], "headers": [...], "detected": {...}, "fields": [...], "hint": "..."}` |
| `service.EditRejected` | 422 | `{"error": "...", "violations": [...], "can_force": bool}` |
| `service.LockedError` | 409 | `{"error": "..."}` |
| anything else | 500 | logged; response is `{"error": "internal error"}` |

`auth()` identifies the caller (session token, admin key, tenant key,
or open). `guard()` enforces the institution boundary and role.
`adminOnly()` gates installation-wide routes. Every state-changing
handler ends with `a.audit(c, instID, "what.did", "detail")` so the
action appears in the audit trail.

---

## The pages: `internal/web`

`web.Web` holds the same dependencies as `api.API` (Store, Gen,
Throttle, AI) plus `SessionTTL`. Pages are registered in `Register`:

```
/                      index (institution list)
/login  /logout        session pages (Plain layout, no top bar)
/admin                 admin dashboard (admin-only)
/i/:id                 institution home
/i/:id/view            the timetable grid
/i/:id/free            free-period view
/i/:id/check           three-way free-time check
/i/:id/runs/:runId     generation report
/i/:id/export          PDF / Excel download
/i/:id/runs/:runId/edit  + entries/:eid/move + lessons/:lid/place + copy
                       hand-editing screens (editor-only)
```

`session(c)` reads the cookie and returns `(*store.User, token)` —
the token is needed to mint a CSRF token for forms. `gate(c, inst)`
redirects anonymous users to `/login?next=...` for private
institutions. `editor(c, inst)` is the editor-or-above variant used by
the edit screens.

Pages render through `html/template` parsed once at startup from the
embedded `templates/*.html`. New templates are added by writing the
file and referencing it; no code change is needed beyond the handler.

---

## The AI helper: `internal/ai`

The AI is **off by default** and only runs when explicitly requested
(`"use_ai": true` on a generate, `?use_ai=true` on a CSV import). It
implements `scheduler.Advisor` and:

- `Hints(p Problem) []Hint` — before solving, suggests hard lessons
  and nice slots. Hints are **preferences only**: the solver still
  enforces every hard rule, and ids and slots are validated.
- `Explain(p, unplaced []Entry) Advice` — after solving, explains in
  plain words what did not fit and what a person could change.
- `MapColumns(headers []string) map[string]string` — when a CSV's
  headers are unfamiliar, guesses the mapping. Every answer must be a
  real header; callers can override with `?map=`.

If Ollama is unreachable, slow, or returns nonsense, the run continues
without it and the report notes why. The AI sees only the lesson list
and unplaced sessions — never the database, never credentials.

Adding a different AI provider later means implementing `Advisor` in
a new package and wiring it in `cmd/timetable/main.go`. Anything an AI
proposes as a concrete placement must go through `scheduler.Check`
first and be saved with `source = "ai"` (the column exists).

---

## When this document changes

Update `ARCHITECTURE.md` whenever:

- a new `internal/...` package is added (one-line entry in the layer
  diagram + a section explaining it),
- a new HTTP route group is added,
- the database schema gains a table or a non-additive change happens,
- the naming rules above change (rare; if it happens, also update
  `CONTRIBUTING.md` §Code style).

This document is the source of truth for "where does this kind of
change belong?". When in doubt, open an issue asking before
implementing.
