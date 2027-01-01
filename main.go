package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/jootd/mocker/auth"
	"github.com/jootd/mocker/database"
	"github.com/jootd/mocker/mocks"
	"github.com/jootd/mocker/reqlog"
	"github.com/jootd/mocker/router"
	"github.com/jootd/mocker/socket" // websocket: optional feature, see docs/websockets.md
	"github.com/jootd/mocker/ui"
	"github.com/jootd/mocker/web/api"
)

// version is set when a release is built.
var version = "dev"

const usage = `Mocker serves fake HTTP backends, with a web UI and an MCP server.

Usage:
  mocker [flags]           start the server
  mocker reset-password [NAME]
                           print a link for choosing a new password
  mocker version           print the version

Flags (or environment variables):
  --addr      ADDR             where to listen (default 127.0.0.1:8080)
                               use :8080 to let other computers in
  --data      MOCKER_DATA      folder for the database
  --url       MOCKER_URL       address people open, such as https://mocks.example.com
  --no-login  MOCKER_NO_LOGIN  let everyone who can reach it change the mocks

MOCKER_PASSWORD sets the password of the first admin, for servers and containers.
Its name is "admin", or MOCKER_USER.
`

type config struct {
	addr, data, command string
	url                 string // public address, or ""
	name                string // for reset-password
	auth                auth.Options
}

func main() {
	log.SetFlags(log.LstdFlags)
	cfg, err := parse(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		fmt.Print(usage)
		return
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n\n%s", err, usage)
		os.Exit(2)
	}
	if err := run(cfg); err != nil {
		log.Fatalln(err)
	}
}

func parse(args []string) (config, error) {
	cfg := config{addr: os.Getenv("ADDR"), data: os.Getenv("MOCKER_DATA"), url: os.Getenv("MOCKER_URL")}
	cfg.auth.User, cfg.auth.Password = os.Getenv("MOCKER_USER"), os.Getenv("MOCKER_PASSWORD")
	if cfg.addr == "" {
		cfg.addr = "127.0.0.1:8080"
	}
	switch v := os.Getenv("MOCKER_NO_LOGIN"); v {
	case "", "0", "false":
	case "1", "true":
		cfg.auth.Off = true
	default:
		return cfg, fmt.Errorf("MOCKER_NO_LOGIN is %q, use true or false", v)
	}

	flags := flag.NewFlagSet("mocker", flag.ContinueOnError)
	flags.SetOutput(discard{})
	flags.StringVar(&cfg.addr, "addr", cfg.addr, "")
	flags.StringVar(&cfg.data, "data", cfg.data, "")
	flags.StringVar(&cfg.url, "url", cfg.url, "")
	flags.BoolVar(&cfg.auth.Off, "no-login", cfg.auth.Off, "")
	showVersion := flags.Bool("version", false, "")

	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		cfg.command, args = args[0], args[1:]
	}
	if cfg.command == "reset-password" && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cfg.name, args = args[0], args[1:]
	}
	if err := flags.Parse(args); err != nil {
		return cfg, err
	}
	if flags.NArg() > 0 {
		return cfg, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	if cfg.url != "" {
		var err error
		if cfg.url, err = publicURL(cfg.url); err != nil {
			return cfg, err
		}
	}
	if *showVersion {
		cfg.command = "version"
	}
	switch cfg.command {
	case "help":
		return cfg, flag.ErrHelp
	case "", "version", "reset-password":
	default:
		return cfg, fmt.Errorf("unknown command %q", cfg.command)
	}
	if cfg.data == "" {
		var err error
		if cfg.data, err = defaultData(); err != nil {
			return cfg, err
		}
	}
	return cfg, nil
}

func publicURL(s string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", fmt.Errorf("the public address is %q, use one like https://mocks.example.com", s)
	}
	if strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("the public address %q has a path. Mocker needs a domain or port of its own", s)
	}
	return u.Scheme + "://" + u.Host, nil
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

// defaultData prefers a ./data that already holds a database.
func defaultData() (string, error) {
	if _, err := os.Stat(filepath.Join("data", "mocker.db")); err == nil {
		return "data", nil
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return "", fmt.Errorf("find a folder for the data (or set --data): %w", err)
		}
		return filepath.Join(dir, "mocker"), nil
	}
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "mocker"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find a folder for the data (or set --data): %w", err)
	}
	return filepath.Join(home, ".local", "share", "mocker"), nil
}

func run(cfg config) error {
	if cfg.command == "version" {
		fmt.Println("mocker", version)
		return nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Before the database: a second copy should fail without touching it.
	var listener net.Listener
	if cfg.command == "" {
		var err error
		if listener, err = net.Listen("tcp", cfg.addr); err != nil {
			if errors.Is(err, syscall.EADDRINUSE) {
				return fmt.Errorf("%s is in use, maybe by another Mocker. Pick another with --addr 127.0.0.1:9000", cfg.addr)
			}
			return err
		}
		defer listener.Close()
	}

	db, err := database.Open(ctx, filepath.Join(cfg.data, "mocker.db"))
	if err != nil {
		return err
	}
	defer db.Close()

	if cfg.command == "reset-password" {
		u, code, err := auth.ResetLink(ctx, db, cfg.name)
		if err != nil {
			return err
		}
		base := cfg.url
		if base == "" {
			base = "http://localhost:8080"
		}
		fmt.Printf("Open this link to choose a new password for %s, within 7 days:\n\n  %s/_mocker/#invite=%s\n", u.Name, base, code)
		if cfg.url == "" {
			fmt.Println("\nIf you open Mocker at another address, use that instead of http://localhost:8080.")
		}
		return nil
	}

	// Mocker has no HTTPS of its own, so an https address means a proxy.
	cfg.auth.BehindProxy = strings.HasPrefix(cfg.url, "https://")
	guard, err := auth.New(ctx, db, cfg.auth)
	if err != nil {
		return err
	}
	handler, err := newHandler(ctx, db, guard, cfg.url)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second,
		// Headers are kept in the request log; this bounds its memory.
		MaxHeaderBytes: 64 << 10}

	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(listener) }()
	if err := greet(ctx, cfg, guard, listener.Addr()); err != nil {
		return err
	}

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}

func greet(ctx context.Context, cfg config, guard *auth.Auth, addr net.Addr) error {
	base, local := "http://"+addr.String(), false
	if tcp, ok := addr.(*net.TCPAddr); ok {
		local = tcp.IP.IsLoopback()
		if local || tcp.IP.IsUnspecified() {
			base = fmt.Sprintf("http://localhost:%d", tcp.Port)
		}
	}
	if cfg.url != "" {
		base = cfg.url
	}
	log.Printf("Mocker %s is running at %s", version, base)
	if path, err := filepath.Abs(cfg.data); err == nil {
		log.Printf("Data is in %s", path)
	}
	if guard.Off() {
		if !local {
			log.Print("WARNING: login is off and other computers can connect. Anyone who can reach this address can change the mocks.")
		}
		return nil
	}
	code, err := guard.SetupCode(ctx)
	if err != nil {
		return err
	}
	if code != "" {
		log.Printf("Create your account to get started: %s/_mocker/#setup=%s", base, code)
	}
	return nil
}

// newHandler puts the admin under /_mocker/ and everything else on the mocks.
// publicURL may be empty.
func newHandler(ctx context.Context, db *sqlx.DB, guard *auth.Auth, publicURL string) (http.Handler, error) {
	store, requests := mocks.NewStore(db), reqlog.New()
	live := router.New(store, requests)
	if err := live.Reload(ctx); err != nil {
		return nil, err
	}
	sockets, err := socket.New(ctx, db) // websocket:
	if err != nil {                     // websocket:
		return nil, err // websocket:
	} // websocket:

	const admin = "/" + api.ReservedProject
	adminMux := http.NewServeMux()
	adminAPI := api.New(store, requests, sockets.After(live.Reload)) // websocket: was live.Reload
	adminMux.Handle(admin+"/api/auth/", http.StripPrefix(admin+"/api/auth", guard.Handler()))
	adminMux.Handle(admin+"/api/", guard.Login(http.StripPrefix(admin+"/api", adminAPI.Handler())))
	adminMux.Handle(admin+"/mcp", guard.Token(adminAPI.MCP(publicURL)))
	adminMux.Handle(admin+"/api/sockets/", guard.Login(http.StripPrefix(admin+"/api/sockets", sockets.API()))) // websocket:
	adminMux.Handle(admin+"/mcp/sockets", guard.Token(sockets.MCP(publicURL)))                                 // websocket:
	adminMux.Handle(admin+"/", http.StripPrefix(admin, ui.Handler()))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.Path; {
		case p == "/":
			http.Redirect(w, r, admin+"/", http.StatusFound)
		case p == admin || len(p) > len(admin) && p[:len(admin)+1] == admin+"/":
			// No other page may frame the admin and trick someone into clicking.
			w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Referrer-Policy", "same-origin")
			adminMux.ServeHTTP(w, r)
		case sockets.Serve(w, r): // websocket: answered, unless it isn't one
		default:
			// Not behind a ServeMux: it would clean and redirect mock paths.
			live.ServeHTTP(w, r)
		}
	}), nil
}
