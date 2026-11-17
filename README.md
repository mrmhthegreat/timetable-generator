# Timetable generator: Go + Fiber

One program that makes weekly timetables for **schools, colleges and universities**
(and anything else: a madrasa, a training centre). Many institutions can share
one installation. Nothing about days, periods, class names or rules is fixed.

[![CI](https://img.shields.io/badge/CI-go%20test%20%2B%20vet-brightgreen)](./.github/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](./LICENSE)
[![Go](https://img.shields.io/badge/Go-1.22%2B-00ADD8)](https://go.dev/)
[![Database](https://img.shields.io/badge/database-SQLite%20%7C%20PostgreSQL-336791)](./DEPLOY.md)

```bash
go mod tidy              # first time only: downloads the libraries
go run ./cmd/timetable   # http://localhost:8080  (uses a file: timetable.db, nothing to install)
./examples/demo.sh       # (second terminal) builds a school and a university department, generates both

# before anyone else can reach it: create the first administrator (this closes the open API)
go run ./cmd/timetable create-user -username you -role admin
```

## Documentation

| File | What it covers |
|---|---|
| [README.md](./README.md) | this overview + API cheat-sheet (you are here) |
| [DEPLOY.md](./DEPLOY.md) | production setup: SQLite vs PostgreSQL, env vars, systemd, Caddy/nginx HTTPS, Docker hardening, backups, key rotation |
| [ARCHITECTURE.md](./ARCHITECTURE.md) | layer diagram, naming rules, where each kind of change belongs |
| [CONTRIBUTING.md](./CONTRIBUTING.md) | how to set up, run tests, format code, send a pull request |
| [SECURITY.md](./SECURITY.md) | how to report a vulnerability privately; scope; hardening checklist |
| [CODE_OF_CONDUCT.md](./CODE_OF_CONDUCT.md) | Contributor Covenant |
| [LICENSE](./LICENSE) | MIT |
| [NOTICE](./NOTICE) | third-party assets (DejaVu fonts) and dependency licenses |

## Choose your database

Set `DATABASE_URL`. The same code and the same tests run on both:

| Database | `DATABASE_URL` | Good for |
|---|---|---|
| SQLite (default) | `sqlite:timetable.db` | one school, your own computer, zero setup |
| PostgreSQL | `postgres://user:pass@host:5432/db?sslmode=disable` | many institutions, a server |

SQLite needs a C compiler on Linux/Mac (`gcc`; Go uses it automatically). On Windows
without one, Go switches to a pure-Go SQLite driver by itself (run `go mod tidy` once).

import a spreadsheet: see "CSV" below.

## How it is organised (and why it is dynamic)

* **Institution** = one tenant (a school, a college, a department). Everything belongs to one.
  Create it with a **preset** (`school`, `college`, `university`, `custom`: `GET /api/presets`)
  or from nothing. A preset only fills in typical bell times and rules, and you can change all of it.
* **Bell schedule** = your periods, breaks included. Any number, any length.
* **Bell-schedule profiles** replace the old fixed "Ramadan" switch. Give a period extra
  times under any name (`ramadan`, `summer`, `exam`...). The timetable itself does not change,
  only the clock times shown. Switch with `PATCH /institutions/:id {"active_profile":"ramadan"}`
  or `?profile=ramadan` on any page.
* **Classes** ("Class 6-B", "BSCS 3rd A"), **subjects**, **teachers**, **rooms** (a free-text
  `kind`: lecture, lab, hall, gym...), and **lessons**: "this teacher teaches these classes, N sessions
  a week, M periods each, in a room of this kind".
* **Rules** are data per institution, not code (`PATCH /institutions/:id {"rules": {...}}`):
  `lab_gap`, `max_group_per_day`, `max_group_consecutive`, `max_teacher_consecutive`,
  `max_lesson_per_day`, plus soft weights. A school and a university just have different values.
  Per teacher: `max_per_day`, `max_per_week`.
* **Unavailable times** for any teacher, room *or class* (`PUT /institutions/:id/unavailable/teacher/7`).
* **Fixed room** (`fixed_room_id`) and **pins** (fix one session at an exact day/period): for human decisions.
* **Merged classes**: one lesson with several `group_ids`. **Retake**: `retake_groups` (max 3): those
  classes must be free while it runs and their students count toward room size.
  *(In the old project the retake model existed but the generator never used it; it works now.)*
* **Approval** pins ONE run, so generating again can never silently change what was approved.

## Generating

`POST /institutions/:id/generate {"timeout_seconds": 20, "seed": 1, "use_ai": false}` → `202` + a run to poll.

1. **Pre-check** first (also `POST .../precheck`): rooms, teachers and classes are counted
   against the week, and impossible setups are refused with a clear reason (add `"force": true` to try anyway).
2. **Search**: fast greedy placement, then a *repair* search that kicks out and re-places sessions
   until everything fits, with several workers in parallel. On timeout you still get the best partial timetable.
3. **Report**: what did not fit, grouped by reason, in plain language. No AI needed.
4. The result is **re-checked by an independent rule checker before it is saved**
   (`GET .../runs/:id/validate` does it again whenever you like).

Same `seed` + `"workers": 1` gives the same timetable.

## CSV import

`POST /institutions/:id/import/csv` (file field `file`, or the CSV as the body). It is all-or-nothing,
repeatable (no duplicates the second time), and adapts to your file:

* delimiter `, ; tab |` is detected; column names are recognised in many spellings
  (`Teacher Name`, `Instructor`, `Faculty`...). `GET /api/import/fields` lists what it understands.
* credit hours (`Theory Cr Hr`, `Lab Cr Hr`), **or** `Periods Per Week` (+ optional `Periods Per Session`),
  **or** both. Optional: `Strength`, `Department`, `Merge`, `Room`.
* `?dry_run=true` checks everything and saves nothing; `?department=CS` imports one department of a shared file.
* unfamiliar headers: `?map=code:Paper&map=class:Cohort` (repeat), or let AI guess: `?use_ai=true`.
  `POST .../import/csv/columns` shows what it would match without importing.
* `?period_minutes=90` converts credit hours: 3 credits = 2 sessions of 90 min, 1 lab credit = one 3-hour session.

## Using AI with Ollama

```bash
ollama pull llama3.1                          # once, any model you like
AI_PROVIDER=ollama OLLAMA_MODEL=llama3.1 go run ./cmd/timetable
curl localhost:8080/api/ai/status             # is Ollama reachable, is the model installed?
```

**The AI helps. It never decides.** It is off unless you ask (`"use_ai": true` on a run, or `?use_ai=true` on an import):

| Where | What the AI does | What protects you |
|---|---|---|
| before solving | suggests which lessons are hardest and nice slots | passed as *preferences* only; ids and slots are validated; **the solver still enforces every hard rule** |
| after solving, if something did not fit | explains in plain words and suggests changes ("add a room", "free Ms Khan's Friday") | shown in the run report; changes nothing |
| CSV import, only if headers are unrecognised | maps your columns | every answer must be a real header; you can override with `?map=` |

If Ollama is down, slow or answers nonsense, the run simply continues without it (the report notes why).
The AI sees only the lesson list and unplaced sessions, never the database.
*Tested against a fake Ollama server that follows its documented API; I could not run a real model while building this, so try `ai/status` first.*

To use a different AI later, implement `scheduler.Advisor` (`Hints`, `Explain`) in your own type: that interface is the only extension point.
Anything an AI proposes as a concrete placement should go through `scheduler.Check` first, and be saved with `source = "ai"` (the column exists).

## Hand-editing a generated timetable

Generate first, then fix what a person knows better. Edits never touch an approved run: **copy it first**
(`POST .../runs/:id/copy`), then edit the copy.

| Call | Does |
|---|---|
| `GET .../runs/:id/entries/:entryId/alternatives` | every day/period/room this session could move to **without a clash**; options that only bend an institution rule say which |
| `GET .../runs/:id/unplaced` and `.../lessons/:lessonId/options` | sessions the generator could not fit, and where each could go |
| `POST .../runs/:id/edits` | `{"edits":[{"op":"move","entry_id":5,"day":2,"start":1}, {"op":"delete","entry_id":9}, {"op":"add","lesson_id":3,"day":0,"start":4}], "force":false}` |

* All edits in one request are applied together or not at all, and only the **end result** is checked,
  so **swapping two sessions is just two moves** in one request.
* `room_id` may be left out: the current room is kept if free, otherwise a suitable free room is chosen.
* **A clash is never allowed** (double booking, a teacher or room that is unavailable, a break, a room too small): `422` with the reason in names ("teacher "Ms Khan" double-booked at Monday period 3").
* **An institution rule can be bent on purpose** (e.g. "max 4 periods in a row"): first `422` with `can_force: true`, then repeat with `"force": true`. It is recorded, and `GET .../validate` lists it under `rule_exceptions`.
* Edited sessions are marked `source: "manual"` and shown as "edited" on the pages. Every edit is in the audit trail.
* On the web: sign in as an editor, open `/i/:id/runs/:runId/edit`, click **✎ move** on a session, pick a place (or remove it).
  Sessions that did not fit are listed under "Still to place".

## Download: PDF and Excel

`GET /api/institutions/:id/export?format=pdf|xlsx&scope=groups|teachers|rooms&id=&run=&profile=`
(or the "Download" links on every page: `/i/:id/export?...`).
It exports the approved run (else the latest), one **page per class / teacher / room** in landscape A4, with the
bell times of the chosen profile. Excel has one sheet per timetable, merged cells for double periods, and an
**"All sessions"** sheet (filterable: day, times, teacher, room, classes) for your own analysis.
Names with accents work (a DejaVu font is bundled, see `internal/export/fonts/LICENSE-DejaVu.txt`).
Not supported: right-to-left scripts such as Urdu or Arabic (the PDF library does not shape them).

## Logins, roles and many institutions (multi-tenant)

Two ways to prove who you are, and they can be mixed:

* **People** log in with a username and password (`POST /api/auth/login` → a token; or the `/login` page).
* **Scripts** use an API key: the admin key (`ADMIN_KEY`) or an institution's own key, shown once when the
  institution is created and valid for that institution only.

| Role | Can |
|---|---|
| **viewer** | look at everything of their institution, download |
| **editor** | + change data, import, generate, hand-edit |
| **owner** | + approve, settings, manage that institution's people, the audit trail |
| **admin** | everything, in every institution (belongs to none) |

People belong to ONE institution (someone at two schools has two logins). An owner cannot make administrators,
cannot see or touch another institution (they get "not found"), and cannot lock themselves out.
Switching someone off, or changing their password, signs them out everywhere immediately.

Safety built in: passwords are stored as bcrypt hashes (8-72 characters); login tokens are random and only their
hash is stored; five wrong passwords lock that account for 15 minutes (shared between the API and the web page, and
an unknown username takes as long to refuse as a real one); web forms carry a CSRF token; the session cookie is
HttpOnly and SameSite=Lax (and Secure over HTTPS); `?next=` redirects only to this site; every important action is in
`GET /institutions/:id/audit`. **Put it behind HTTPS** (a reverse proxy such as Caddy or nginx) if it leaves your own network.

```bash
timetable create-user -username you -role admin                       # first administrator (asks for a password)
timetable create-user -username ali -role editor -institution 1       # more people (or use the API)
# Docker / scripts: ADMIN_USER + ADMIN_PASSWORD create the first admin at start-up if it does not exist
# SESSION_HOURS=12 sets how long a login lasts
```
With no users and no `ADMIN_KEY` the API is **open** (convenient on your own computer, and it warns at start-up).
Creating the first user or setting `ADMIN_KEY` closes it.

**Private pages.** Timetable pages are public by default (like a notice board). `PATCH /institutions/:id {"public_pages": false}`
makes an institution's pages (and downloads) need a login by someone who belongs to it.

## Pages

`/` · `/admin` (administrators only — summary tiles, every institution, every user, the global audit feed, AI status) · `/i/:id` · `/i/:id/view?type=all|group|teacher|room&id=` · `/i/:id/free?type=...&id=` ·
`/i/:id/check?teacher=&group=&room=` (when all chosen are free together) · `/i/:id/runs/:runId` (report) · `/i/:id/runs/:runId/edit` (hand-editing, editor+ only).
They show the approved run if there is one, else the newest (marked "not approved"). Print-friendly. Public unless the institution turned that off.

`/login` is the sign-in page; `/admin` redirects anonymous visitors there with `?next=/admin`. Signed-in non-admins get a 403.

## API cheat-sheet (`/api`)

```
POST/GET   /institutions            GET/PATCH /institutions/:id        POST /institutions/:id/rotate-key
PUT/GET    /institutions/:id/periods
POST/GET   /institutions/:id/{rooms|teachers|groups|subjects}          PUT/DELETE .../:rid
PUT        /institutions/:id/unavailable/{teacher|room|group}/:rid     GET .../unavailable
POST/GET   /institutions/:id/lessons        DELETE .../lessons/:rid
POST       .../lessons/:lid/retake          DELETE .../lessons/:lid/retake/:gid
POST       .../lessons/:lid/pins            DELETE /institutions/:id/pins/:pid
POST       /institutions/:id/import/csv     POST .../import/csv/columns
POST       /institutions/:id/precheck       POST .../generate         GET .../runs[/:runId]
GET        .../runs/:runId/entries?teacher_id=&room_id=&group_id=     GET .../runs/:runId/validate
POST       .../runs/:runId/copy             POST .../runs/:runId/edits
GET        .../runs/:runId/unplaced         GET .../runs/:runId/entries/:entryId/alternatives
GET        .../runs/:runId/lessons/:lessonId/options
POST       .../runs/:runId/approve          GET/DELETE .../approval
GET        /institutions/:id/export?format=pdf|xlsx&scope=...
POST       /auth/login  /auth/logout  /auth/password          GET /auth/me
GET/POST   /institutions/:id/users          PATCH/DELETE .../users/:uid        GET .../audit
GET/POST   /users    PATCH/DELETE /users/:uid                                  (administrators)
GET        /presets  /import/fields  /ai/status
```
Day `0` = first of the institution's `working_days`; period `0` = first row of its bell schedule.

## Project map and tests

```
cmd/timetable        the program (server + create-user)
internal/scheduler   the engine: no database, no HTTP; rules, solver, checker, pre-check, Advisor
internal/store       database/sql layer: SQLite + PostgreSQL, embedded schema
internal/service     presets, generator, hand-editing, CSV importer, export assembly
internal/auth        passwords, tokens, roles, login throttle
internal/grid        the weekly-table model shared by pages, PDF and Excel
internal/export      PDF and Excel writers
internal/ai          Ollama client (the only AI provider today)
internal/api         JSON API under /api
internal/web         HTML pages (login, institutions, timetable grid, edit screens, /admin dashboard)
internal/server      wires everything into one Fiber app
```
See [ARCHITECTURE.md](./ARCHITECTURE.md) for the layer diagram and the
naming rules a contributor should follow.

`go test ./...` runs everything on SQLite. `make pg` then `make test-pg` runs the database,
service and API tests on PostgreSQL too. The solver is tested with problems **built to be solvable**
(including ones with 100% full rooms), random problems checked by an independent rule checker,
and the old project's real data.

GitHub Actions runs `gofmt -l`, `go vet`, `go build`, `go test -race` on every push and PR
(see [.github/workflows/ci.yml](./.github/workflows/ci.yml)), plus the PostgreSQL tests against
a `postgres:16` service container.

## Not done

* One timetable shared across several institutions (a teacher who works in two departments is two records, so
  nothing stops them being booked in both at once).
* Right-to-left text in PDFs (Urdu, Arabic); `.xlsx` *import* (save as CSV); password reset by email (an owner
  or administrator resets it with `PATCH .../users/:uid {"new_password": ...}`); drag-and-drop editing (the edit
  screen is click-based, and everything is also available in the API).
* The pure-Go SQLite driver (`modernc.org/sqlite`, used only when CGO is off, e.g. Windows without gcc) is the one
  code path I could not compile in my build environment.
* Real Ollama models: tested only against a fake Ollama server that follows its documented API.
