VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: run build test test-pg pg tidy site release-snapshot
tidy:  ; go mod tidy
run:   ; go run ./cmd/timetable
build: ; go build -ldflags "$(LDFLAGS)" -o timetable ./cmd/timetable
test:  ; go test ./...
# same tests on PostgreSQL (start it with `make pg` first)
test-pg: ; TEST_DATABASE_URL="postgres://timetable:timetable@localhost:5432/timetable?sslmode=disable" go test -p 1 ./internal/store ./internal/service ./internal/server
pg:    ; docker compose up -d db
# build the website into ./_site (needs: pip install markdown)
site:  ; python3 site/build.py
# try the cross-platform release locally without publishing (needs goreleaser)
release-snapshot: ; goreleaser release --snapshot --clean
