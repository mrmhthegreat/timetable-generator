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
	"github.com/mrmhthegreat/timetable-generator/internal/mail"
	"github.com/mrmhthegreat/timetable-generator/internal/netlock"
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
		case "2fa-enable":
			os.Exit(twoFactor(os.Args[2:], true))
		case "2fa-disable":
			os.Exit(twoFactor(os.Args[2:], false))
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
  timetable 2fa-enable -username NAME   turn on two-factor sign-in for someone
  timetable 2fa-disable -username NAME  turn it off (lost phone)
  timetable version             print the version

Environment (see DEPLOY.md):
  DATABASE_URL    sqlite:timetable.db (default) or postgres://user:pass@host/db
  PORT            8080
  ADMIN_KEY       key for scripts using the JSON API
  ADMIN_USER, ADMIN_PASSWORD   create the first administrator at start-up
  SESSION_HOURS   how long a login lasts (default 12)
  HOST            address to listen on (default: all, or 127.0.0.1 while the API is still open)
  REQUIRE_LOGIN   true = every page needs a sign-in
  TLS_CERT, TLS_KEY   serve HTTPS directly; FORCE_HTTPS=true redirects http to https
  SMTP_HOST, SMTP_PORT, SMTP_USER, SMTP_PASS, SMTP_FROM, PUBLIC_URL   password reset by email
  RATE_LIMIT      most requests per minute per address (default 300, 0 = off)

Locks (see docs "Locking it down"):
  SITE_ALLOW_IPS, SITE_DENY_IPS, ALLOW_COUNTRIES, DENY_COUNTRIES, ALLOW_CITIES
  ADMIN_ALLOW_IPS, ADMIN_ALLOW_COUNTRIES, ADMIN_ALLOW_CITIES
  GEOIP_DB (GeoLite2 .mmdb), COUNTRY_HEADER, PROXY_HEADER, TRUSTED_PROXIES
  AI_PROVIDER=ollama, OLLAMA_URL, OLLAMA_MODEL   optional AI helper
`)
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func splitList(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' }) {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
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

	policy, err := netlock.FromEnv()
	if err != nil {
		log.Printf("lock settings rejected: %v", err)
		return 1
	}
	proxies := splitList(os.Getenv("TRUSTED_PROXIES"))
	proxyHeader := strings.TrimSpace(os.Getenv("PROXY_HEADER"))
	if (proxyHeader != "" || policy.CountryHeader != "") && len(proxies) == 0 {
		log.Printf("PROXY_HEADER and COUNTRY_HEADER are only safe with TRUSTED_PROXIES (the addresses of your proxy or CDN); otherwise anyone could fake their address or country")
		return 1
	}
	if policy.CountryHeader != "" && proxyHeader == "" {
		proxyHeader = "X-Forwarded-For"
	}
	log.Printf("access rules: %s", policy.Describe())
	requireLogin := strings.EqualFold(env("REQUIRE_LOGIN", ""), "true") || env("REQUIRE_LOGIN", "") == "1"
	rate := 300
	if n, err := strconv.Atoi(env("RATE_LIMIT", "300")); err == nil && n >= 0 {
		rate = n
	}

	mailer, err := mail.FromEnv()
	if err != nil {
		log.Printf("email settings rejected: %v", err)
		return 1
	}
	publicURL := strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_URL")), "/")
	if mailer != nil && !strings.HasPrefix(publicURL, "http") {
		log.Printf("PUBLIC_URL is required with SMTP_HOST (for example PUBLIC_URL=https://timetable.example.edu): reset links are built from it, never from the request, so nobody can poison them")
		return 1
	}
	if mailer != nil {
		log.Printf("password reset by email is on (SMTP %s:%d)", mailer.Host, mailer.Port)
	}
	certFile, keyFile := strings.TrimSpace(os.Getenv("TLS_CERT")), strings.TrimSpace(os.Getenv("TLS_KEY"))
	if (certFile == "") != (keyFile == "") {
		log.Printf("TLS_CERT and TLS_KEY must be set together")
		return 1
	}
	forceHTTPS := strings.EqualFold(env("FORCE_HTTPS", ""), "true") || env("FORCE_HTTPS", "") == "1"

	ttl := 12 * time.Hour
	if h, err := strconv.Atoi(env("SESSION_HOURS", "12")); err == nil && h > 0 {
		ttl = time.Duration(h) * time.Hour
	}

	helper := ai.FromEnv()
	if helper != nil {
		log.Printf("AI helper: Ollama %s, model %s", helper.BaseURL, helper.Model)
	}

	app, _ := server.New(server.Config{
		Store: st, AI: helper, AdminKey: adminKey, SessionTTL: ttl,
		Policy: policy, RequireLogin: requireLogin, RateLimit: rate,
		ProxyHeader: proxyHeader, TrustedProxies: proxies,
		Mailer: mailer, PublicURL: publicURL, ForceHTTPS: forceHTTPS || certFile != "",
	})

	// While the API is still open (no key, no users) only this computer may connect.
	host := strings.TrimSpace(os.Getenv("HOST"))
	if has, _ := st.HasUsers(ctx); host == "" && adminKey == "" && !has {
		host = "127.0.0.1"
		log.Printf("the API is open, so the server only accepts connections from this computer (127.0.0.1). " +
			"Create the first administrator (timetable create-user -username you -role admin) and restart to open it to the network, or set HOST=0.0.0.0 to override")
	}
	if !requireLogin {
		log.Printf("note: timetable pages are public unless an institution turns that off. Set REQUIRE_LOGIN=true to require a sign-in everywhere")
	}
	addr := host + ":" + env("PORT", "8080")
	errc := make(chan error, 1)
	go func() {
		if certFile != "" {
			errc <- app.ListenTLS(addr, certFile, keyFile)
			return
		}
		errc <- app.Listen(addr)
	}()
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
	email := fs.String("email", "", "email address (used for password reset links)")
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
		pw = askPassword("Password (8-72 characters; it is not shown as you type): ")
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
	if strings.TrimSpace(*email) != "" {
		if err := st.SetEmail(ctx, u.ID, *email); err != nil {
			fmt.Fprintf(os.Stderr, "create-user: the user was created but the email could not be saved: %v\n", err)
			return 1
		}
	}
	fmt.Printf("created %s %q (id %d)\n", u.Role, u.Username, u.ID)
	return 0
}

// askPassword reads a password without showing it when typed at a terminal,
// and reads a plain line when input is piped in.
func askPassword(prompt string) string {
	fmt.Fprint(os.Stderr, prompt)
	if pw, ok := readHidden(); ok {
		return pw
	}
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimRight(line, "\r\n")
}

// twoFactor turns two-factor sign-in on or off for one person.
func twoFactor(args []string, enable bool) int {
	name := "2fa-disable"
	if enable {
		name = "2fa-enable"
	}
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	username := fs.String("username", "", "the person's login name")
	issuer := fs.String("issuer", "Timetable", "name shown in the authenticator app")
	_ = fs.Parse(args)
	if strings.TrimSpace(*username) == "" {
		fmt.Fprintf(os.Stderr, "%s: -username is required\n", name)
		return 2
	}
	ctx := context.Background()
	st, err := store.Open(ctx, env("DATABASE_URL", "sqlite:timetable.db"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: cannot open the database: %v\n", name, err)
		return 1
	}
	defer st.Close()
	u, _, err := st.UserByUsername(ctx, *username)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: no user %q\n", name, *username)
		return 1
	}
	if !enable {
		if err := st.SetTOTP(ctx, u.ID, "", false); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
			return 1
		}
		fmt.Printf("two-factor sign-in is now off for %q\n", u.Username)
		return 0
	}
	secret := auth.NewTOTPSecret()
	fmt.Printf("Add this account to an authenticator app (Google Authenticator, Microsoft Authenticator, Aegis, 1Password...).\n\n")
	fmt.Printf("  Setup key (type it in, time-based): %s\n", secret)
	fmt.Printf("  Or open this link on your phone:    %s\n\n", auth.TOTPURI(*issuer, u.Username, secret))
	fmt.Fprint(os.Stderr, "Enter the 6-digit code the app now shows, to confirm it works: ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	if _, ok := auth.VerifyTOTP(secret, strings.TrimSpace(line), time.Now()); !ok {
		fmt.Fprintln(os.Stderr, "That code is not right, so two-factor sign-in was NOT turned on. Check the phone's clock and try again.")
		return 1
	}
	if err := st.SetTOTP(ctx, u.ID, secret, true); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
		return 1
	}
	fmt.Printf("Two-factor sign-in is now on for %q. If the phone is lost, run: timetable 2fa-disable -username %s\n", u.Username, u.Username)
	return 0
}
