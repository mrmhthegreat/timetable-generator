//go:build cgo

package store

import _ "github.com/mattn/go-sqlite3" // needs a C compiler (gcc); used when CGO is on

const sqliteDriver = "sqlite3"

// SQLiteDriver is the registered database/sql driver name (used by the legacy importer).
const SQLiteDriver = sqliteDriver
