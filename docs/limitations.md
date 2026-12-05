# Limitations

An honest list of what is not done or not fully proven. Contributions are welcome; see [Contributing](contributing.html).

| Area | Status |
|---|---|
| **Teachers shared between institutions** | Supported through `person_key` (see [Concepts](concepts.html)). It compares **approved** timetables only, by weekday and clock time using each institution's `default` bell schedule. Records are linked by key, not merged into one profile. |
| **Right-to-left text in PDFs** | Supported with a built-in shaper (see [Languages](languages.html)). It is a compact implementation for short texts such as cell labels: no vowel marks, and Nastaliq-style fonts are not supported. The bundled font lacks two Urdu letters, which get look-alikes unless you supply a font. |
| **Interface languages** | English, Urdu and Arabic. Messages from the JSON API and a few server messages stay in English. |
| **Password reset by email** | Supported when SMTP is configured. Tested against the message format, not against every mail provider. An owner or administrator can always reset a password through the API. |
| **Two-factor sign-in** | Time-based codes (RFC 6238, checked against the standard test vector). Set up from the command line; there is no web page for it and no recovery codes: an owner, administrator or the server operator turns it off for someone who lost their phone. |
| **Country and city locks** | Use a MaxMind GeoLite2 file that you download yourself. IP location is approximate, and a VPN defeats it. |
| **Pure-Go SQLite driver** | Release binaries and the Docker image use `modernc.org/sqlite` (no C compiler needed). CI builds and tests it on every push. Source builds with a C compiler use `mattn/go-sqlite3`. |
| **Substitutes** | The system suggests who is free; it does not record who was assigned. |
| **Undo** | Keeps the last 30 hand edits per run and undoes them in order. Generating a run or approving it is not an edit and is not undone. |
| **Real Ollama models** | Tested against a fake Ollama server that follows its documented API. Check `GET /api/ai/status` first. |
