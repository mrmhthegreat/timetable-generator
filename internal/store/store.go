// Package store is the database layer. It uses only database/sql with portable
// SQL, so the same code runs on SQLite (a single file, nothing to install) and
// on PostgreSQL. Pick one with the DATABASE_URL setting:
//
//	sqlite:timetable.db                       (default)
//	postgres://user:pass@host:5432/dbname
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("already exists")
)

// InvalidError is a problem with what the caller sent (maps to HTTP 400).
type InvalidError struct{ Msg string }

func (e InvalidError) Error() string { return e.Msg }

func invalid(f string, a ...any) error { return InvalidError{fmt.Sprintf(f, a...)} }

// mapErr turns driver-specific errors into the few our callers care about.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	m := err.Error()
	switch {
	case strings.Contains(m, "UNIQUE constraint failed"), strings.Contains(m, "duplicate key value"):
		return ErrConflict
	case strings.Contains(m, "FOREIGN KEY constraint failed"), strings.Contains(m, "violates foreign key"):
		return invalid("a referenced record does not exist")
	case strings.Contains(m, "CHECK constraint failed"), strings.Contains(m, "violates check constraint"):
		return invalid("a value is out of range")
	}
	return err
}

type Store struct {
	DB      *sql.DB
	Dialect string // "sqlite" or "postgres"
}

// Open connects using a DATABASE_URL-style string and applies the schema.
func Open(ctx context.Context, dsn string) (*Store, error) {
	dsn = strings.TrimSpace(dsn)
	var s *Store
	switch {
	case strings.HasPrefix(dsn, "postgres://"), strings.HasPrefix(dsn, "postgresql://"):
		db, err := sql.Open("postgres", dsn)
		if err != nil {
			return nil, err
		}
		db.SetMaxOpenConns(10)
		s = &Store{DB: db, Dialect: "postgres"}
	default:
		path := strings.TrimPrefix(strings.TrimPrefix(dsn, "sqlite://"), "sqlite:")
		if path == "" {
			path = "timetable.db"
		}
		if path != ":memory:" && !strings.HasPrefix(path, "file:") {
			path = "file:" + path
		}
		if path == ":memory:" {
			path = "file::memory:"
		}
		db, err := sql.Open(sqliteDriver, path)
		if err != nil {
			return nil, err
		}
		// One connection: SQLite allows one writer anyway, an in-memory
		// database lives per connection, and PRAGMAs stay in force.
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
		db.SetConnMaxLifetime(0)
		for _, p := range []string{"PRAGMA foreign_keys = ON", "PRAGMA busy_timeout = 5000", "PRAGMA journal_mode = WAL"} {
			if _, err := db.ExecContext(ctx, p); err != nil {
				return nil, fmt.Errorf("%s: %w", p, err)
			}
		}
		s = &Store{DB: db, Dialect: "sqlite"}
	}
	if err := s.DB.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("cannot reach database: %w", err)
	}
	if err := s.migrate(ctx); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.DB.Close() }

// migrate applies the numbered migrations that have not run yet. A database
// created by an older version of this program (before migrations existed) is
// upgraded in place: version 1 is idempotent and changes nothing there.
func (s *Store) migrate(ctx context.Context) error {
	id := "INTEGER PRIMARY KEY AUTOINCREMENT"
	if s.Dialect == "postgres" {
		id = "BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY"
	}
	if _, err := s.DB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	var have int
	if err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&have); err != nil {
		return err
	}
	for i, ddl := range migrations {
		v := i + 1
		if v <= have {
			continue
		}
		ddl = strings.ReplaceAll(ddl, "{{ID}}", id)
		err := s.tx(ctx, func(c conn) error {
			if _, err := c.x.ExecContext(ctx, ddl); err != nil {
				return err
			}
			_, err := c.exec(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, v, now())
			return err
		})
		if err != nil {
			return fmt.Errorf("migration %d: %w", v, err)
		}
	}
	return nil
}

// ---- small query helpers: one code path for *sql.DB and *sql.Tx -------------

type execer interface {
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
}

type conn struct {
	x  execer
	pg bool
}

func (s *Store) c() conn { return conn{s.DB, s.Dialect == "postgres"} }

// rebind rewrites ? placeholders to $1, $2... for PostgreSQL.
func (c conn) rebind(q string) string {
	if !c.pg {
		return q
	}
	var b strings.Builder
	n := 0
	for _, r := range q {
		if r == '?' {
			n++
			b.WriteString("$" + strconv.Itoa(n))
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (c conn) exec(ctx context.Context, q string, a ...any) (sql.Result, error) {
	r, err := c.x.ExecContext(ctx, c.rebind(q), a...)
	return r, mapErr(err)
}
func (c conn) query(ctx context.Context, q string, a ...any) (*sql.Rows, error) {
	r, err := c.x.QueryContext(ctx, c.rebind(q), a...)
	return r, mapErr(err)
}
func (c conn) row(ctx context.Context, q string, a ...any) *sql.Row {
	return c.x.QueryRowContext(ctx, c.rebind(q), a...)
}

// insertID runs an INSERT and returns the new id (works on SQLite >= 3.35 and PostgreSQL).
func (c conn) insertID(ctx context.Context, q string, a ...any) (int64, error) {
	var id int64
	err := c.row(ctx, q+" RETURNING id", a...).Scan(&id)
	return id, mapErr(err)
}

func (s *Store) tx(ctx context.Context, fn func(c conn) error) error {
	t, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = t.Rollback() }()
	if err := fn(conn{t, s.Dialect == "postgres"}); err != nil {
		return err
	}
	return t.Commit()
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }
