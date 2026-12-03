# Getting started

You can be generating timetables in a few minutes. Pick whichever way suits you.

## Option 1: download a release

Every release has a ready-made program for Linux, macOS and Windows (Intel/AMD and ARM). Nothing else needs to be installed.

1. Open the [Releases page](https://github.com/mrmhthegreat/timetable-generator/releases/latest) and download the archive for your system.
2. Unpack it and run `timetable` (Windows: `timetable.exe`).
3. Open <http://localhost:8080>.

The data is kept in a single file, `timetable.db`, next to where you started the program.

## Option 2: Docker

```bash
docker run -p 8080:8080 -v timetable-data:/data \
  -e ADMIN_USER=admin -e ADMIN_PASSWORD='choose-a-long-one' \
  ghcr.io/mrmhthegreat/timetable-generator:latest
```

Or clone the repository and use `docker compose up`.

## Option 3: from source

You need [Go](https://go.dev/dl/) (the version in `go.mod`).

```bash
git clone https://github.com/mrmhthegreat/timetable-generator.git
cd timetable-generator
go run ./cmd/timetable
```

## Create the first administrator

Until a user or `ADMIN_KEY` exists, the API is open. That is convenient on your own computer and unsafe on a network. Close it straight away:

```bash
timetable create-user -username you -role admin
```

You are asked for a password (8 to 72 characters). Then sign in at `/login` and open `/admin`.

## Create an institution and generate

The demo script builds a school and a university department from the sample files and generates both:

```bash
./examples/demo.sh
```

To do it by hand:

```bash
# 1. a school with typical bell times and rules
curl -X POST localhost:8080/api/institutions -H "Authorization: Bearer $ADMIN_KEY" \
  -H "Content-Type: application/json" \
  -d '{"name":"Springfield High","kind":"school","preset":"school"}'

# 2. import teachers, subjects, classes and lessons (CSV or .xlsx)
curl -X POST localhost:8080/api/institutions/1/import/csv \
  -H "Authorization: Bearer $ADMIN_KEY" --data-binary @examples/school.csv

# 3. generate (returns a run to poll)
curl -X POST localhost:8080/api/institutions/1/generate \
  -H "Authorization: Bearer $ADMIN_KEY" -H "Content-Type: application/json" \
  -d '{"timeout_seconds":20}'
```

Open <http://localhost:8080/i/1> to see the result, download PDF or Excel, or edit by hand.

## Choose a database

| Database | `DATABASE_URL` | Good for |
|---|---|---|
| SQLite (default) | `sqlite:timetable.db` | one school, your own computer, zero setup |
| PostgreSQL | `postgres://user:pass@host:5432/db?sslmode=disable` | many institutions, a server |

The same code and the same tests run on both. Production settings are in [Deployment](deployment.html).
