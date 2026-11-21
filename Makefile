.PHONY: run build test test-pg pg tidy
tidy:  ; go mod tidy
run:   ; go run ./cmd/timetable
build: ; go build -o timetable ./cmd/timetable
test:  ; go test ./...
# same tests on PostgreSQL (start it with `make pg` first)
test-pg: ; TEST_DATABASE_URL="postgres://timetable:timetable@localhost:5432/timetable?sslmode=disable" go test -p 1 ./internal/store ./internal/service ./internal/server
pg:    ; docker compose up -d db
