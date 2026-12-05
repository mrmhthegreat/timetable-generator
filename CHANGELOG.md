# Changelog

All notable changes. Releases are created automatically from commits to `main`
(see the README); this file records the human-readable highlights.

## Unreleased

### Added
- **Locks.** IP allow and block lists, country and city rules (MaxMind GeoLite2 or a CDN country header), an administrator-only allow-list, `REQUIRE_LOGIN` for sign-in on every page, a per-address rate limit, and security headers. See [Locking it down](docs/locking-down.md).
- **Urdu and Arabic**: interface in English, Urdu and Arabic (right to left), and right-to-left text in PDFs with correct letter joining.
- **Undo** for hand edits; **substitute teacher** suggestions; **freeze** an institution.
- **Two-factor sign-in** with authenticator apps (`timetable 2fa-enable`); **password reset by email**; hidden password typing in `create-user`.
- **HTTPS**: `TLS_CERT`/`TLS_KEY`, `FORCE_HTTPS`, Secure cookies.
- Approving a timetable that would double-book a linked teacher is refused (`force` to override); `GET /api/people`.
- Lint (golangci-lint) in CI.
- **Shared teachers.** Records with the same `person_key` in different institutions are never booked at the same clock time in approved timetables.
- Drag-and-drop editing on the web edit screen.
- `.xlsx` import (previously CSV only).
- Redesigned admin dashboard, sign-in page and institution pages.
- `timetable create-user`, `timetable version`, graceful shutdown.
- Automatic releases (binaries for Linux, macOS and Windows; Docker image), GitHub Pages website and documentation.

### Changed
- While the API is open (no `ADMIN_KEY`, no users) the server listens on `127.0.0.1` only.
- Release binaries and Docker image use the pure-Go SQLite driver.
- Go module path is now `github.com/mrmhthegreat/timetable-generator`.

### Fixed
- `cmd/timetable/main.go` was excluded by `.gitignore` and missing from the repository.
