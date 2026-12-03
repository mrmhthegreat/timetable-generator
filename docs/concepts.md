# Concepts

## Institutions

An **institution** is one tenant: a school, a college or a department. Everything belongs to one. Create it from a **preset** (`school`, `college`, `university`, `custom`; see `GET /api/presets`) or from nothing. A preset only fills in typical bell times and rules, and you can change all of it.

## The building blocks

- **Bell schedule**: your periods, breaks included. Any number, any length.
- **Classes** ("Class 6-B", "BSCS 3rd A"), **subjects**, **teachers** and **rooms**. A room has a free-text `kind` such as lecture, lab, hall or gym.
- **Lessons**: "this teacher teaches these classes, N sessions a week, M periods each, in a room of this kind".
- **Merged classes**: one lesson with several `group_ids`.
- **Retake**: `retake_groups` (up to 3). Those classes must be free while it runs, and their students count towards room size.
- **Unavailable times** for any teacher, room or class.
- **Fixed room** and **pins**: fix one session at an exact day and period. For human decisions.

## Bell-schedule profiles

Give a period extra times under any name (`ramadan`, `summer`, `exam`). The timetable itself does not change, only the clock times shown. Switch with `PATCH /institutions/:id {"active_profile":"ramadan"}` or `?profile=ramadan` on any page.

## Rules are data

Rules belong to the institution, not to the code (`PATCH /institutions/:id {"rules": {...}}`):

`lab_gap`, `max_group_per_day`, `max_group_consecutive`, `max_teacher_consecutive`, `max_lesson_per_day`, plus soft weights. Per teacher: `max_per_day`, `max_per_week`. A school and a university simply have different values.

## Generating

`POST /institutions/:id/generate {"timeout_seconds": 20, "seed": 1, "use_ai": false}` returns `202` and a run to poll.

1. **Pre-check.** Rooms, teachers and classes are counted against the week. Impossible setups are refused with a clear reason (add `"force": true` to try anyway).
2. **Search.** Fast greedy placement, then a repair search that removes and re-places sessions until everything fits, using several workers in parallel. On timeout you still get the best partial timetable.
3. **Report.** What did not fit, grouped by reason, in plain language.
4. **Verify.** The result is re-checked by an independent rule checker before it is saved. `GET .../runs/:id/validate` repeats the check whenever you like.

The same `seed` with `"workers": 1` produces the same timetable.

**Approval** pins one run, so generating again can never silently change what was approved.

## Editing by hand

Edits never touch an approved run: copy it first (`POST .../runs/:id/copy`), then edit the copy.

- **On the web**, sign in as an editor and open the run's edit page. **Drag a session onto an empty period**, or click **move** to see every clash-free day, period and room. Sessions that did not fit are listed under "Still to place".
- **Through the API**, `POST .../runs/:id/edits` takes a list of `move`, `delete` and `add` operations.

Rules for edits:

- All edits in one request are applied together or not at all, and only the end result is checked. Swapping two sessions is two moves in one request.
- A clash is never allowed (double booking, an unavailable teacher or room, a break, a room too small). You get `422` with the reason in names.
- An institution rule can be bent on purpose: the first answer is `422` with `can_force: true`; repeat with `"force": true`. It is recorded and listed under `rule_exceptions` in the validation report.
- Edited sessions are marked `source: "manual"` and every edit is in the audit trail.

## Exports

`GET /api/institutions/:id/export?format=pdf|xlsx&scope=groups|teachers|rooms&id=&run=&profile=`, or the Download links on every page. It exports the approved run (else the latest), one landscape A4 page per class, teacher or room. Excel has one sheet per timetable with merged cells for double periods, plus an "All sessions" sheet you can filter.

## AI helper (optional)

```bash
ollama pull llama3.1
AI_PROVIDER=ollama OLLAMA_MODEL=llama3.1 timetable
curl localhost:8080/api/ai/status
```

**The AI helps. It never decides.** It is off unless you ask (`"use_ai": true` on a run, `?use_ai=true` on an import).

| Where | What the AI does | What protects you |
|---|---|---|
| Before solving | Suggests which lessons are hardest and good slots | Passed as preferences only; the solver still enforces every hard rule |
| After solving | Explains what did not fit and suggests changes | Shown in the report; changes nothing |
| Import | Maps unfamiliar column headers | Every answer must be a real header; override with `?map=` |

If Ollama is down, slow or answers nonsense, the run simply continues without it. The AI sees only the lesson list and unplaced sessions, never the database.
