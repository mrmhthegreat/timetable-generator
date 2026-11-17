//go:build !cgo

package store

import _ "modernc.org/sqlite" // pure Go, no C compiler needed; used when CGO is off (e.g. Windows without gcc)

const sqliteDriver = "sqlite"

// SQLiteDriver is the registered database/sql driver name (used by the legacy importer).
const SQLiteDriver = sqliteDriver
