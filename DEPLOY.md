# Deployment guide

This guide walks through putting Timetable on a real server: choosing a
database, configuring environment variables, running it under systemd,
putting it behind a TLS-terminating reverse proxy (Caddy or nginx),
hardening Docker, and rotating keys.

If you only want to try it locally, the [README](./README.md) has a
three-line quick start. **This document is for when other people will
reach the port.**

---

## 1. Pick a database

| Database | `DATABASE_URL` | Use when |
|---|---|---|
| SQLite | `sqlite:/var/lib/timetable/timetable.db` | one institution, low traffic, no separate DB to manage |
| PostgreSQL | `postgres://user:pass@localhost:5432/timetable?sslmode=disable` | many institutions, concurrent editors, a server |

SQLite is fine up to a few concurrent editors — the write workload is
small (a generate runs in the engine, then writes the result in one
transaction). PostgreSQL is the right choice when:

- more than one institution shares the install,
- more than five editors work at the same time, or
- you want point-in-time backups via `pg_dump`.

SQLite needs a C compiler at build time (`gcc`). On Windows without
one, the pure-Go driver is used automatically. The compiled binary has
no runtime dependency on a compiler.

---

## 2. Environment variables

| Variable | Required | Default | Purpose |
|---|---|---|---|
| `DATABASE_URL` | yes | `sqlite:timetable.db` | connection string |
| `PORT` | no | `8080` | HTTP listen port |
| `ADMIN_KEY` | **strongly recommended** | — | admin API key; protects the JSON API |
| `ADMIN_USER` | no | — | bootstrap admin username (with `ADMIN_PASSWORD`) |
| `ADMIN_PASSWORD` | no | — | bootstrap admin password (8–72 chars) |
| `SESSION_HOURS` | no | `12` | how long a login lasts |
| `AI_PROVIDER` | no | — | set to `ollama` to enable the AI helper |
| `OLLAMA_URL` | no | `http://localhost:11434` | Ollama base URL |
| `OLLAMA_MODEL` | no | `llama3.1` | model name |

`ADMIN_KEY` and the first user

- With no `ADMIN_KEY` and no users at all, the JSON API is **open**.
  The server logs a clear warning at start-up. Fine on your own
  computer; not safe on a network.
- Setting `ADMIN_KEY` closes the API: scripts must send it as
  `Authorization: Bearer $ADMIN_KEY` (or `X-API-Key: $ADMIN_KEY`). It
  is also what an administrator uses for full-power API calls.
- Creating the first user (either `timetable create-user` or
  `ADMIN_USER` + `ADMIN_PASSWORD` at start-up) closes the open path
  even if `ADMIN_KEY` is empty. People then log in with username and
  password.

**Pick a long random `ADMIN_KEY`** (at least 32 bytes):
`openssl rand -hex 32`. Store it in your secrets manager or a `.env`
file owned by root, mode `0600`.

---

## 3. Run under systemd (Linux)

The easiest way is to download the binary for your server from the
[latest release](https://github.com/mrmhthegreat/timetable-generator/releases/latest)
(verify it against `checksums.txt`) and install it:

```bash
tar xzf timetable_*_linux_amd64.tar.gz
sudo install -m 0755 timetable /usr/local/bin/timetable
```

Or build it yourself from source:

```bash
go build -o /usr/local/bin/timetable ./cmd/timetable
```

Release binaries and the Docker image use the pure-Go SQLite driver
(no C compiler). A source build uses the C driver when `gcc` is
available; both read the same database file.

Create the data directory and a system user:

```bash
sudo useradd --system --no-create-home --shell /usr/sbin/nologin timetable
sudo mkdir -p /var/lib/timetable
sudo chown timetable:timetable /var/lib/timetable
```

Put secrets in `/etc/timetable.env` (owner root, mode `0600`):

```bash
sudo tee /etc/timetable.env >/dev/null <<'EOF'
DATABASE_URL=sqlite:/var/lib/timetable/timetable.db
ADMIN_KEY=__paste_your_32_byte_hex__
ADMIN_USER=admin
ADMIN_PASSWORD=__paste_a_long_random_password__
SESSION_HOURS=12
PORT=8080
EOF
sudo chown root:timetable /etc/timetable.env
sudo chmod 640 /etc/timetable.env
```

The systemd unit (`/etc/systemd/system/timetable.service`):

```ini
[Unit]
Description=Timetable generator
After=network.target

[Service]
Type=simple
User=timetable
Group=timetable
EnvironmentFile=/etc/timetable.env
ExecStart=/usr/local/bin/timetable
Restart=on-failure
RestartSec=5

# Hardening
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
ReadWritePaths=/var/lib/timetable
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
RestrictNamespaces=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
SystemCallFilter=@system-service
SystemCallFilter=~@privileged @resources
SystemCallArchitectures=native

[Install]
WantedBy=multi-user.target
```

Enable and start:

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now timetable
sudo journalctl -u timetable -f      # follow logs
```

`MemoryDenyWriteExecute=yes` is safe for the Go binary on most modern
kernels (Go's runtime uses `mmap` with `PROT_NONE` reservations, not
`PROT_EXEC` on data). If the kernel refuses, drop that line and file
an issue.

---

## 4. TLS-terminating reverse proxy

Put the app behind a reverse proxy that terminates TLS. The app sets
`Secure` on its session cookie only when it sees `X-Forwarded-Proto:
https` (or `https` directly), so the proxy **must** set the header.

### Caddy (recommended — automatic HTTPS)

`/etc/caddy/Caddyfile`:

```caddy
timetable.example.org {
    reverse_proxy localhost:8080
}
```

`sudo systemctl reload caddy` and Caddy obtains a Let's Encrypt
certificate for `timetable.example.org` automatically. No extra config.

### nginx

```nginx
server {
    listen 443 ssl http2;
    server_name timetable.example.org;

    ssl_certificate     /etc/letsencrypt/live/timetable.example.org/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/timetable.example.org/privkey.pem;
    ssl_protocols TLSv1.2 TLSv1.3;

    client_max_body_size 25m;          # CSV uploads can be large

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}

server {                                # redirect HTTP → HTTPS
    listen 80;
    server_name timetable.example.org;
    return 301 https://$host$request_uri;
}
```

Issue the certificate with
`sudo certbot --nginx -d timetable.example.org`.

---

## 5. Docker / Docker Compose

A ready-made multi-architecture image is published to
`ghcr.io/mrmhthegreat/timetable-generator` on every release (tags `latest`,
`1.2.3` and `1.2`). It runs as a non-root user and keeps its database in `/data`.

The bundled `docker-compose.yml` is good for evaluation. For production
harden it:

```yaml
services:
  app:
    build: .
    ports: ["127.0.0.1:8080:8080"]   # only listen on localhost; the proxy fronts it
    environment:
      DATABASE_URL: postgres://timetable:${DB_PASSWORD}@db:5432/timetable?sslmode=disable
      ADMIN_KEY: ${ADMIN_KEY}        # from .env, never in the image
      ADMIN_USER: admin
      ADMIN_PASSWORD: ${ADMIN_PASSWORD}
      SESSION_HOURS: 12
    volumes: ["data:/data"]
    restart: unless-stopped
    read_only: true                  # the binary writes nothing to its own filesystem
    tmpfs:
      - /tmp                          # PDF/Excel generation writes here
    security_opt:
      - no-new-privileges:true
    cap_drop: [ALL]
  db:
    image: postgres:16
    environment:
      POSTGRES_USER: timetable
      POSTGRES_PASSWORD: ${DB_PASSWORD}
      POSTGRES_DB: timetable
    volumes: ["pgdata:/var/lib/postgresql/data"]
    restart: unless-stopped
volumes:
  data:
  pgdata:
```

`.env` (next to the compose file, git-ignored):

```
ADMIN_KEY=__32_byte_hex__
ADMIN_PASSWORD=__long_random__
DB_PASSWORD=__long_random__
```

`docker compose --env-file .env up -d`.

The `read_only: true` flag means the container's filesystem is
immutable; the only writable paths are `/data` (the volume) and `/tmp`
(the tmpfs). If you switch back to SQLite, set
`DATABASE_URL=sqlite:/data/timetable.db` so the database lives in the
volume.

---

## 6. Backups

- **SQLite**: stop the server (or use `sqlite3 file ".backup '/backup/timetable-$(date +%F).db'"` while it runs). Copy the `.db` file off the host daily.
- **PostgreSQL**: `pg_dump -Fc timetable | gzip > timetable-$(date +%F).dump.gz` daily; keep 14 days locally and 90 days in cold storage.
- **`ADMIN_KEY` and `ADMIN_PASSWORD`**: store in your secrets manager. If `ADMIN_KEY` is lost, set a new one in the environment and restart — old keys stop working immediately.

Test restoring a backup into a throwaway VM at least once a quarter. An untested backup is not a backup.

---

## 7. Rotating keys and passwords

| What | How |
|---|---|
| `ADMIN_KEY` | generate a new value (`openssl rand -hex 32`), set it in the environment, restart. The old key stops working the moment the new process starts. |
| Institution tenant key | `POST /api/institutions/:id/rotate-key` with the admin key. The old key is invalidated immediately; the response shows the new key once. |
| A user's password | `PATCH /api/users/:uid {"new_password": "..."}` as an owner or administrator. Every active session for that user is revoked. |
| Your own password | sign in, then `POST /api/auth/password`. All other sessions are signed out. |

Rotating the `ADMIN_KEY` does not log anyone out — the session cookie
is independent. To force everyone to log in again, restart the server
**and** truncate the `sessions` table (or wait for the `SESSION_HOURS`
TTL to expire).

---

## 8. Health check

`GET /health` returns `{"ok":true,"database":"sqlite"}` with no
authentication. Wire your load balancer or uptime monitor to it. A 5xx
or a slow response means the server or the database is down.

---

## 9. Logs

The server logs each request to stderr in Fiber's default format
(`time | status | latency | ip | method | path | ua`). Under systemd
these go to `journalctl -u timetable`. To ship them to a central
collector, set `journald`'s `ForwardToSyslog=yes` or run
`journalctl -u timetable -f -o json | your-shipper`.

The server **never** logs passwords, session tokens, or API keys. The
audit log inside the database (`GET /api/institutions/:id/audit`, or
the global feed on `/admin`) records every important action with the
actor, the institution, and a short detail line.

---

## 10. Capacity planning (rough numbers)

| Load | Resource |
|---|---|
| One school, ~30 teachers, ~30 classes, ~80 rooms, ~600 lessons | generates in 2–10 seconds on a 4-core 2 GHz VM, <500 MB RAM |
| One university department, ~80 teachers, ~40 classes, ~120 lessons | 5–20 seconds, same VM |
| 10 concurrent editors doing hand-edits | <100 MB RAM, CPU only during generation |
| One generate with `use_ai=true` and a 7B local model | +30–90 seconds wall time (Ollama's latency, not the solver) |

The solver parallelises across `runtime.NumCPU()` workers. A 2-core VM
is the practical minimum; 4 cores is comfortable; more cores help
proportionally for very large problems.

---

## 11. Upgrading

1. Read `CHANGELOG.md` (if present) and the release notes for
   breaking changes.
2. On a staging copy: `git pull && go test ./... && go build -o
   /tmp/timetable ./cmd/timetable`, then run against a copy of your
   production database and smoke-test a generate + an export.
3. On production: stop the service, replace the binary, start. Schema
   migrations are additive (`CREATE TABLE IF NOT EXISTS` plus
   `ALTER TABLE ADD COLUMN`), so no manual migration step is needed
   for minor versions.
4. Verify `/health` and `/admin` after the restart.

If you skip a major version, upgrade through each major in sequence
rather than jumping multiple majors at once.

---

## Email (password reset) and HTTPS

Password reset links are sent through any SMTP server:

```bash
SMTP_HOST=smtp.example.edu
SMTP_PORT=587                      # 465 = TLS from the start; anything else upgrades with STARTTLS
SMTP_USER=timetable@example.edu
SMTP_PASS=...
SMTP_FROM="Timetable <timetable@example.edu>"
PUBLIC_URL=https://timetable.example.edu
```

`PUBLIC_URL` is required: links in the email are built from it, never from the request, so nobody can send a poisoned link. If a password is configured the program refuses to send it over an unencrypted connection.

HTTPS: `TLS_CERT` and `TLS_KEY` serve it directly, or put Caddy in front (it gets free certificates automatically) and set `FORCE_HTTPS=true`. A minimal `Caddyfile`:

```
timetable.example.edu {
    reverse_proxy 127.0.0.1:8080
}
```

See [Locking it down](docs/locking-down.md) for IP, country and city rules, two-factor sign-in and freezing.
