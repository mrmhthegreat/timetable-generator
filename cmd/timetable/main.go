// Command timetable is the timetable generator: the web server, the JSON API
// and a small command line for administration.
//
//	timetable                       start the server (configuration comes from the environment)
//	timetable create-user ...       create a login (administrator, owner, editor or viewer)
//	timetable version               print the version
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mrmhthegreat/timetable-generator/internal/ai"
	"github.com/mrmhthegreat/timetable-generator/internal/auth"
	"github.com/mrmhthegreat/timetable-generator/internal/server"
	"github.com/mrmhthegreat/timetable-generator/internal/store"
	"github.com/mrmhthegreat/timetable-generator/internal/web"
)

// Set at build time by the release pipeline:
//
//	-ldflags "-X main.version=v1.2.3 -X main.commit=abc1234 -X main.date=2026-01-01"
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "create-user":
			os.Exit(createUser(os.Args[2:]))
		case "version", "-version", "--version", "-v":
			fmt.Printf("timetable %s (commit %s, built %s)\n", version, commit, date)
			return
		case "help", "-h", "-help", "--help":
			usage()
			return
		default:
			fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
			usage()
			os.Exit(2)
		}
	}
	os.Exit(serve())
}

func usage() {
	fmt.Print(`Timetable generator

Usage:
  timetable                     start the server
  timetable create-user [flags] create a login (run "timetable create-user -h")
  timetable version             print the version

Environment (see DEPLOY.md):
  DATABASE_URL    sqlite:timetable.db (default) or postgres://user:pass@host/db
  PORT            8080
  ADMIN_KEY       key for scripts using the JSON API
  ADMIN_USER, ADMIN_PASSWORD   create the first administrator at start-up
  SESSION_HOURS   how long a login lasts (default 12)
  AI_PROVIDER=ollama, OLLAMA_URL, OLLAMA_MODEL   optional AI helper
`)
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func serve() int {
	ctx := context.Background()
	web.Version = version

	st, err := store.Open(ctx, env("DATABASE_URL", "sqlite:timetable.db"))
	if err != nil {
		log.Printf("cannot open the database: %v", err)
		return 1
	}
	defer st.Close()

	// Optional: create the first administrator from the environment (Docker, systemd).
	if u, pw := strings.TrimSpace(os.Getenv("ADMIN_USER")), os.Getenv("ADMIN_PASSWORD"); u != "" && pw != "" {
		if _, _, err := st.UserByUsername(ctx, u); errors.Is(err, store.ErrNotFound) {
			hash, herr := auth.HashPassword(pw)
			if herr != nil {
				log.Printf("ADMIN_PASSWORD rejected: %v", herr)
				return 1
			}
			if _, cerr := st.CreateUser(ctx, store.User{Username: u, Role: store.RoleAdmin, DisplayName: "Administrator"}, hash); cerr != nil {
				log.Printf("cannot create the administrator %q: %v", u, cerr)
				return 1
			}
			log.Printf("created administrator %q", u)
		} else if err != nil {
			log.Printf("cannot check for administrator %q: %v", u, err)
			return 1
		}
	}

	adminKey := strings.TrimSpace(os.Getenv("ADMIN_KEY"))
	if has, _ := st.HasUsers(ctx); adminKey == "" && !has {
		log.Printf("WARNING: no ADMIN_KEY and no users: the API is OPEN. Fine on your own computer. " +
			"Before anyone else can reach it, run: timetable create-user -username you -role admin")
	}

	ttl := 12 * time.Hour
	if h, err := strconv.Atoi(env("SESSION_HOURS", "12")); err == nil && h > 0 {
		ttl = time.Duration(h) * time.Hour
	}

	helper := ai.FromEnv()
	if helper != nil {
		log.Printf("AI helper: Ollama %s, model %s", helper.BaseURL, helper.Model)
	}

	app, _ := server.New(server.Config{Store: st, AI: helper, AdminKey: adminKey, SessionTTL: ttl})

	addr := ":" + env("PORT", "8080")
	errc := make(chan error, 1)
	go func() { errc <- app.Listen(addr) }()
	log.Printf("timetable %s listening on %s (database: %s)", version, addr, st.Dialect)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	select {
	case err := <-errc:
		log.Printf("server stopped: %v", err)
		return 1
	case sig := <-stop:
		log.Printf("%s received, shutting down", sig)
		if err := app.ShutdownWithTimeout(10 * time.Second); err != nil {
			log.Printf("shutdown: %v", err)
			return 1
		}
	}
	return 0
}

func createUser(args []string) int {
	fs := flag.NewFlagSet("create-user", flag.ExitOnError)
	username := fs.String("username", "", "login name (3+ characters, no spaces)")
	role := fs.String("role", "viewer", "admin, owner, editor or viewer")
	inst := fs.Int64("institution", 0, "institution id (required for every role except admin)")
	display := fs.String("display-name", "", "name shown in the page header")
	password := fs.String("password", "", "password (8-72 characters); prefer the TIMETABLE_PASSWORD variable or typing it when asked, so it stays out of your shell history")
	_ = fs.Parse(args)

	if strings.TrimSpace(*username) == "" {
		fmt.Fprintln(os.Stderr, "create-user: -username is required")
		fs.Usage()
		return 2
	}
	pw := *password
	if pw == "" {
		pw = os.Getenv("TIMETABLE_PASSWORD")
	}
	if pw == "" {
		fmt.Fprint(os.Stderr, "Password (8-72 characters; what you type is visible): ")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		pw = strings.TrimRight(line, "\r\n")
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "create-user: %v\n", err)
		return 1
	}

	ctx := context.Background()
	st, err := store.Open(ctx, env("DATABASE_URL", "sqlite:timetable.db"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "create-user: cannot open the database: %v\n", err)
		return 1
	}
	defer st.Close()

	u, err := st.CreateUser(ctx, store.User{
		Username: *username, DisplayName: *display, Role: strings.ToLower(*role), InstitutionID: *inst,
	}, hash)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			fmt.Fprintf(os.Stderr, "create-user: the username %q is already taken\n", *username)
		} else {
			fmt.Fprintf(os.Stderr, "create-user: %v\n", err)
		}
		return 1
	}
	fmt.Printf("created %s %q (id %d)\n", u.Role, u.Username, u.ID)
	return 0
}
