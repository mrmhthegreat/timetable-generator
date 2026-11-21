# Security policy

## Reporting a vulnerability

**Do not open a public GitHub issue** for a security problem. Report it
privately instead:

1. Email **security@<this-project's-domain>** (replace with a real
   address before the first public release), or
2. Use GitHub's private vulnerability reporting:
   [Security advisories → New advisory](../../security/advisories/new).

Please include:

- A clear description of the issue and its impact.
- The exact version (`git rev-parse --short HEAD` or release tag).
- The database in use (SQLite or PostgreSQL).
- A minimal reproduction: HTTP request, payload, env vars (with secrets
  redacted), and the response you saw.
- Any logs from the server (the server never logs secrets, so raw logs
  are fine to share).

You will receive an acknowledgement within **72 hours** and a fix or
mitigation timeline within **14 days**. We will credit you in the
release notes unless you ask us not to.

## Supported versions

| Version | Supported | Until |
|---|---|---|
| latest `main` + the most recent release tag | yes | next release + 30 days |
| older release tags | no | — |

Security fixes are applied to `main` and back-ported to the most recent
release tag if the fix is not itself a major version bump. Older tags
are not maintained; upgrade to the latest release.

## Scope

The following are **in scope** for this policy. Anything not on this
list is a regular bug — open a normal GitHub issue.

- **Authentication bypass.** Logging in without a valid password or
  token; forging a session cookie; bypassing the rate limiter.
- **Authorisation bypass.** A viewer reading or changing data of an
  institution they do not belong to; an editor approving a run; an
  owner creating administrators; an institution's tenant key working
  for another institution.
- **SQL injection.** Any user-controlled input reaching a SQL query
  unparameterised.
- **IDOR (insecure direct object reference).** Guessing an `:id`
  exposes data the caller should not see.
- **CSRF.** A state-changing POST succeeds without a valid CSRF token.
- **Stored XSS.** User-supplied text (institution name, lesson label,
  display name) rendered in a page without escaping.
- **Open redirect.** `?next=` or any other redirect parameter sends
  the user off-site.
- **Path traversal.** A CSV import path or export filename escapes its
  intended directory.
- **Information disclosure.** Error messages, audit log entries or
  exports that include another tenant's data, password hashes, session
  tokens or API key hashes.
- **Denial of service specific to the engine.** A CSV file or lesson
  configuration that hangs the solver past its `timeout_seconds`, or
  causes unbounded memory growth (a single lesson with a million
  sessions, an unavailable time set with a million entries, etc.).

Rate-limiting wrong passwords (5 → 15 minute lockout) is by design; an
account lockout caused by deliberate password guessing is **not** a
vulnerability.

## Out of scope

- Self-hosted misconfiguration (exposed `ADMIN_KEY`, world-readable
  `/etc/timetable.env`, no HTTPS). The DEPLOY guide covers the correct
  setup; a misconfigured install is the operator's responsibility.
- Vulnerabilities in third-party dependencies that are already patched
  in their latest version — run `go list -m -u all` and upgrade.
- Social engineering of operators or users.
- Attacks requiring physical access to the server.

## Disclosure

Once a fix is released we publish a GitHub Security Advisory with a
description, affected versions, patched versions, and credit to the
reporter. We publish **after** the patched release is available and
give operators 30 days to upgrade before publishing full technical
details.

## Hardening checklist (for operators)

- [ ] `ADMIN_KEY` set to a 32-byte random value.
- [ ] First admin user created (or `ADMIN_USER` + `ADMIN_PASSWORD`).
- [ ] Behind HTTPS (Caddy / nginx with Let's Encrypt).
- [ ] `SESSION_HOURS` not longer than 24.
- [ ] `public_pages: false` set on any institution whose timetables
      should not be visible to the open internet (`PATCH
      /api/institutions/:id {"public_pages": false}`).
- [ ] The server runs as a non-root system user with `NoNewPrivileges`
      (see DEPLOY.md §systemd).
- [ ] Backups tested by restoring into a throwaway VM.
- [ ] Audit log (`/admin` for admins, or `GET /api/institutions/:id/
      audit`) reviewed periodically.
