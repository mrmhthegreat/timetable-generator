FROM golang:1.22 AS build
WORKDIR /src
COPY . .
RUN go mod tidy && CGO_ENABLED=1 go build -o /timetable ./cmd/timetable

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=build /timetable /usr/local/bin/timetable
VOLUME /data
EXPOSE 8080
CMD ["timetable"]
