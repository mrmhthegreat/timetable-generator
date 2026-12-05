package store

// migrations are portable SQL, applied in order, each exactly once.
// {{ID}} becomes the right auto-id column per database.
// NEVER edit an old entry: add a new one at the end.
// Every table hangs off an institution (the tenant), so one installation can
// serve many schools, colleges and universities.
var migrations = []string{`
CREATE TABLE IF NOT EXISTS institutions (
    id             {{ID}},
    name           TEXT NOT NULL,
    kind           TEXT NOT NULL,
    working_days   TEXT NOT NULL DEFAULT '1,2,3,4,5',
    active_profile TEXT NOT NULL DEFAULT 'default',
    rules          TEXT NOT NULL DEFAULT '{}',
    meta           TEXT NOT NULL DEFAULT '{}',
    api_key_hash   TEXT NOT NULL DEFAULT '',
    created_at     TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS periods (
    id             {{ID}},
    institution_id BIGINT NOT NULL REFERENCES institutions(id) ON DELETE CASCADE,
    idx            INTEGER NOT NULL,
    label          TEXT NOT NULL DEFAULT '',
    is_break       BOOLEAN NOT NULL DEFAULT FALSE,
    UNIQUE (institution_id, idx)
);

-- Named bell schedules ("default", "ramadan", "summer", "exam"...). Same
-- periods, different clock times. The institution picks the active profile.
CREATE TABLE IF NOT EXISTS period_times (
    institution_id BIGINT NOT NULL REFERENCES institutions(id) ON DELETE CASCADE,
    idx            INTEGER NOT NULL,
    profile        TEXT NOT NULL,
    start_time     TEXT NOT NULL,
    end_time       TEXT NOT NULL,
    PRIMARY KEY (institution_id, idx, profile)
);

CREATE TABLE IF NOT EXISTS rooms (
    id             {{ID}},
    institution_id BIGINT NOT NULL REFERENCES institutions(id) ON DELETE CASCADE,
    name           TEXT NOT NULL,
    kind           TEXT NOT NULL DEFAULT 'lecture',
    capacity       INTEGER NOT NULL DEFAULT 0,
    UNIQUE (institution_id, name)
);

CREATE TABLE IF NOT EXISTS teachers (
    id             {{ID}},
    institution_id BIGINT NOT NULL REFERENCES institutions(id) ON DELETE CASCADE,
    name           TEXT NOT NULL,
    max_per_day    INTEGER NOT NULL DEFAULT 0,
    max_per_week   INTEGER NOT NULL DEFAULT 0,
    UNIQUE (institution_id, name)
);

CREATE TABLE IF NOT EXISTS student_groups (
    id             {{ID}},
    institution_id BIGINT NOT NULL REFERENCES institutions(id) ON DELETE CASCADE,
    name           TEXT NOT NULL,
    level          TEXT NOT NULL DEFAULT '',
    strength       INTEGER NOT NULL DEFAULT 0,
    UNIQUE (institution_id, name)
);

CREATE TABLE IF NOT EXISTS subjects (
    id             {{ID}},
    institution_id BIGINT NOT NULL REFERENCES institutions(id) ON DELETE CASCADE,
    code           TEXT NOT NULL,
    name           TEXT NOT NULL,
    UNIQUE (institution_id, code)
);

-- Times a teacher / room / class can never be used. kind: teacher|room|group.
CREATE TABLE IF NOT EXISTS unavailable (
    institution_id BIGINT NOT NULL REFERENCES institutions(id) ON DELETE CASCADE,
    kind           TEXT NOT NULL,
    ref_id         BIGINT NOT NULL,
    day            INTEGER NOT NULL,
    period         INTEGER NOT NULL,
    PRIMARY KEY (kind, ref_id, day, period)
);

CREATE TABLE IF NOT EXISTS lessons (
    id                  {{ID}},
    institution_id      BIGINT NOT NULL REFERENCES institutions(id) ON DELETE CASCADE,
    subject_id          BIGINT NOT NULL REFERENCES subjects(id) ON DELETE CASCADE,
    teacher_id          BIGINT NOT NULL REFERENCES teachers(id) ON DELETE CASCADE,
    room_kind           TEXT NOT NULL DEFAULT 'lecture',
    fixed_room_id       BIGINT REFERENCES rooms(id) ON DELETE SET NULL,
    sessions_per_week   INTEGER NOT NULL DEFAULT 1 CHECK (sessions_per_week > 0),
    periods_per_session INTEGER NOT NULL DEFAULT 1 CHECK (periods_per_session > 0),
    is_lab              BOOLEAN NOT NULL DEFAULT FALSE
);

CREATE TABLE IF NOT EXISTS lesson_groups (
    lesson_id BIGINT NOT NULL REFERENCES lessons(id) ON DELETE CASCADE,
    group_id  BIGINT NOT NULL REFERENCES student_groups(id) ON DELETE CASCADE,
    PRIMARY KEY (lesson_id, group_id)
);

CREATE TABLE IF NOT EXISTS lesson_retake_groups (
    lesson_id BIGINT NOT NULL REFERENCES lessons(id) ON DELETE CASCADE,
    group_id  BIGINT NOT NULL REFERENCES student_groups(id) ON DELETE CASCADE,
    students  INTEGER NOT NULL DEFAULT 0 CHECK (students >= 0),
    PRIMARY KEY (lesson_id, group_id)
);

-- A pin fixes one session of a lesson at an exact day/period (and optionally room).
CREATE TABLE IF NOT EXISTS pins (
    id           {{ID}},
    lesson_id    BIGINT NOT NULL REFERENCES lessons(id) ON DELETE CASCADE,
    day          INTEGER NOT NULL,
    start_period INTEGER NOT NULL,
    room_id      BIGINT REFERENCES rooms(id) ON DELETE SET NULL
);

CREATE TABLE IF NOT EXISTS generation_runs (
    id             {{ID}},
    institution_id BIGINT NOT NULL REFERENCES institutions(id) ON DELETE CASCADE,
    status         TEXT NOT NULL DEFAULT 'queued',
    seed           BIGINT NOT NULL DEFAULT 0,
    placed         INTEGER NOT NULL DEFAULT 0,
    total          INTEGER NOT NULL DEFAULT 0,
    params         TEXT NOT NULL DEFAULT '{}',
    report         TEXT NOT NULL DEFAULT '{}',
    error          TEXT NOT NULL DEFAULT '',
    created_at     TEXT NOT NULL
);

-- source says who produced a row: 'solver', 'manual' or 'ai'.
CREATE TABLE IF NOT EXISTS timetable_entries (
    id           {{ID}},
    run_id       BIGINT NOT NULL REFERENCES generation_runs(id) ON DELETE CASCADE,
    lesson_id    BIGINT NOT NULL REFERENCES lessons(id) ON DELETE CASCADE,
    day          INTEGER NOT NULL,
    start_period INTEGER NOT NULL,
    duration     INTEGER NOT NULL,
    room_id      BIGINT NOT NULL REFERENCES rooms(id) ON DELETE CASCADE,
    teacher_id   BIGINT NOT NULL REFERENCES teachers(id) ON DELETE CASCADE,
    source       TEXT NOT NULL DEFAULT 'solver'
);
CREATE INDEX IF NOT EXISTS idx_entries_run     ON timetable_entries (run_id, day, start_period);
CREATE INDEX IF NOT EXISTS idx_entries_teacher ON timetable_entries (run_id, teacher_id);
CREATE INDEX IF NOT EXISTS idx_entries_room    ON timetable_entries (run_id, room_id);
CREATE INDEX IF NOT EXISTS idx_lessons_inst    ON lessons (institution_id);

-- Approval pins ONE run, so regenerating never silently changes what was approved.
CREATE TABLE IF NOT EXISTS approvals (
    institution_id BIGINT PRIMARY KEY REFERENCES institutions(id) ON DELETE CASCADE,
    run_id         BIGINT NOT NULL REFERENCES generation_runs(id) ON DELETE CASCADE,
    approved_by    TEXT NOT NULL DEFAULT '',
    effective_from TEXT NOT NULL DEFAULT '',
    approved_at    TEXT NOT NULL
);
`, `
-- v2: logins, roles, audit trail, private pages
ALTER TABLE institutions ADD COLUMN public_pages BOOLEAN NOT NULL DEFAULT TRUE;

CREATE TABLE IF NOT EXISTS users (
    id             {{ID}},
    institution_id BIGINT REFERENCES institutions(id) ON DELETE CASCADE, -- NULL = administrator of the whole installation
    username       TEXT NOT NULL UNIQUE,
    display_name   TEXT NOT NULL DEFAULT '',
    password_hash  TEXT NOT NULL,
    role           TEXT NOT NULL,   -- admin | owner | editor | viewer
    active         BOOLEAN NOT NULL DEFAULT TRUE,
    created_at     TEXT NOT NULL,
    last_login     TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS sessions (
    token_hash TEXT PRIMARY KEY,   -- only a hash of the token is stored
    user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL
);

-- Who did what. No foreign keys on purpose: the history outlives what it describes.
CREATE TABLE IF NOT EXISTS audit_log (
    id             {{ID}},
    institution_id BIGINT NOT NULL DEFAULT 0,
    user_id        BIGINT NOT NULL DEFAULT 0,
    actor          TEXT NOT NULL,
    action         TEXT NOT NULL,
    detail         TEXT NOT NULL DEFAULT '',
    at             TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_inst ON audit_log (institution_id, id);
`, `
-- v3: the same real person working in several institutions (shared teachers)
ALTER TABLE teachers ADD COLUMN person_key TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_teachers_person ON teachers (person_key);
`, `
-- v4: two-factor sign-in, e-mail addresses, password reset, frozen institutions, undo history
ALTER TABLE users ADD COLUMN email        TEXT    NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN totp_secret  TEXT    NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN totp_enabled BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE users ADD COLUMN totp_last    BIGINT  NOT NULL DEFAULT 0;
ALTER TABLE institutions ADD COLUMN locked BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE IF NOT EXISTS password_resets (
    token_hash TEXT PRIMARY KEY,   -- only a hash of the emailed token is stored
    user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL
);

-- A copy of a run's sessions taken just before each hand edit, so the edit can be undone.
CREATE TABLE IF NOT EXISTS run_snapshots (
    id         {{ID}},
    run_id     BIGINT NOT NULL REFERENCES generation_runs(id) ON DELETE CASCADE,
    actor      TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    placed     INTEGER NOT NULL,
    total      INTEGER NOT NULL,
    status     TEXT NOT NULL,
    entries    TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_snapshots_run ON run_snapshots (run_id, id);
`}
