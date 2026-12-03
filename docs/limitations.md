# Limitations

Honest list of what is not done yet. Contributions are welcome; see [Contributing](contributing.html).

| Area | Status |
|---|---|
| **One timetable shared across institutions** | Not supported. A teacher who works in two departments is two records, so nothing stops them being booked in both at once. |
| **Right-to-left text in PDF export** (Urdu, Arabic) | Not supported. The PDF library does not shape those scripts. Use the Excel export for these languages. |
| **Password reset by email** | Not built in. An owner or administrator resets it with `PATCH .../users/:uid {"new_password": ...}`. |
| **Pure-Go SQLite driver** | Release binaries and the Docker image use `modernc.org/sqlite` (no C compiler needed). CI builds and tests it on every push. Source builds with a C compiler use `mattn/go-sqlite3`. |
| **Real Ollama models** | Tested against a fake Ollama server that follows its documented API. Check `GET /api/ai/status` first. |

## Recently added

- `.xlsx` import (previously CSV only).
- Drag-and-drop editing on the web edit screen (previously click-based; the API always supported edits).
