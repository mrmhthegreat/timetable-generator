# syntax=docker/dockerfile:1
ARG GO_VERSION=1.26
FROM golang:${GO_VERSION}-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG COMMIT=none
# Pure-Go SQLite driver: no C compiler, one static binary, builds for any CPU.
RUN CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
      -o /timetable ./cmd/timetable \
 && mkdir /data

FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.title="Timetable Generator" \
      org.opencontainers.image.description="Clash-free timetables for schools, colleges and universities" \
      org.opencontainers.image.source="https://github.com/mrmhthegreat/timetable-generator" \
      org.opencontainers.image.licenses="MIT"
COPY --from=build /timetable /usr/local/bin/timetable
COPY --from=build --chown=65532:65532 /data /data
ENV DATABASE_URL=sqlite:/data/timetable.db
VOLUME /data
EXPOSE 8080
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/timetable"]
