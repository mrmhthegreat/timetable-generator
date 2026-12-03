# API reference

The JSON API lives under `/api`. Authenticate with `Authorization: Bearer <token or key>` or `X-API-Key: <key>`. With no users and no `ADMIN_KEY` configured the API is open (local use only).

## Endpoints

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

## Pages

| Path | Shows |
|---|---|
| `/` | Institution list |
| `/login` | Sign-in page |
| `/admin` | Administration dashboard (administrators only) |
| `/i/:id` | An institution: view, free time and check tools, runs |
| `/i/:id/view?type=all\|group\|teacher\|room&id=` | A timetable |
| `/i/:id/free?type=...&id=` | Free periods |
| `/i/:id/check?teacher=&group=&room=` | When all chosen are free together |
| `/i/:id/runs/:runId` | Run report |
| `/i/:id/runs/:runId/edit` | Hand-editing with drag and drop (editors and above) |
| `/health` | Health check, JSON |

Pages show the approved run if there is one, otherwise the newest (marked "not approved"). They are print-friendly and public unless the institution turned that off.

## Errors

Errors are JSON with a plain-language message. Validation problems are `400`, clashes in edits are `422` (with `can_force: true` if only an institution rule is bent), unknown or inaccessible records are `404`.
