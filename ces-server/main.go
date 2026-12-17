package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/yujinping/ces/ces-server/internal/auth"
	"github.com/yujinping/ces/ces-server/internal/checker"
	"github.com/yujinping/ces/ces-server/internal/config"
	"github.com/yujinping/ces/ces-server/internal/discover"
	"github.com/yujinping/ces/ces-server/internal/httpapi"
	"github.com/yujinping/ces/ces-server/internal/scheduler"
	"github.com/yujinping/ces/ces-server/internal/store"
)

//go:embed all:web/dist
var webDist embed.FS

const serverVersion = "0.1.0"

// Dependencies allows tests to inject the embedded frontend, discoverer,
// clock and scheduler timer. Zero values use production defaults.
type Dependencies struct {
	StaticFS   fs.FS
	Discoverer *discover.Discoverer
	Logger     *slog.Logger
	Now        func() time.Time
	After      func(time.Duration) <-chan time.Time
}

func defaultStaticFS() (fs.FS, error) {
	sub, err := fs.Sub(webDist, "web/dist")
	if err != nil {
		return nil, fmt.Errorf("embedded web assets: %w", err)
	}
	return sub, nil
}

// initServer creates the database, generates an administrator token and stores
// only its hash. It refuses to run a second time against the same database.
func initServer(ctx context.Context, cfg config.Config) (string, error) {
	if err := cfg.Validate(); err != nil {
		return "", err
	}
	if strings.TrimSpace(cfg.AdminTokenFile) == "" {
		return "", errors.New("admin token file path is required")
	}
	if _, err := os.Stat(cfg.AdminTokenFile); err == nil {
		return "", fmt.Errorf("already initialized: %s already exists", cfg.AdminTokenFile)
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("stat admin token file: %w", err)
	}
	st, err := store.Open(ctx, cfg.DBPath)
	if err != nil {
		return "", err
	}
	defer st.Close()
	if _, exists, err := st.AdminTokenHash(ctx); err != nil {
		return "", err
	} else if exists {
		return "", errors.New("already initialized: an administrator token already exists in the database")
	}
	plain, hash := auth.NewAdminToken()
	if err := config.WriteAdminTokenFile(cfg.AdminTokenFile, plain); err != nil {
		return "", err
	}
	created, err := st.SetAdminTokenHash(ctx, hash, false)
	if err != nil {
		_ = os.Remove(cfg.AdminTokenFile)
		return "", err
	}
	if !created {
		_ = os.Remove(cfg.AdminTokenFile)
		return "", errors.New("already initialized: an administrator token already exists in the database")
	}
	return plain, nil
}

// reconcileAdminToken ensures the database hash matches the configured token.
// An explicit env token is authoritative; a token file must match an existing
// database hash.
func reconcileAdminToken(ctx context.Context, st *store.Store, cfg config.Config, token string) error {
	hash := auth.HashToken(token)
	stored, exists, err := st.AdminTokenHash(ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(cfg.AdminToken) != "" {
		if !exists || stored != hash {
			return st.SetSetting(ctx, store.SettingAdminTokenHash, hash)
		}
		return nil
	}
	if !exists {
		_, err := st.SetAdminTokenHash(ctx, hash, false)
		return err
	}
	if stored != hash {
		return errors.New("admin token file does not match the token hash in the database; set CES_SERVER_ADMIN_TOKEN to override")
	}
	return nil
}

// Run starts the HTTP control plane (embedded admin UI, device API, admin API)
// and the in-process scheduler, blocking until ctx is cancelled.
func Run(ctx context.Context, cfg config.Config, deps Dependencies) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	token, err := config.ResolveAdminToken(cfg.AdminToken, cfg.AdminTokenFile)
	if err != nil {
		return err
	}
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	staticFS := deps.StaticFS
	if staticFS == nil {
		staticFS, err = defaultStaticFS()
		if err != nil {
			return err
		}
	}
	discoverer := deps.Discoverer
	if discoverer == nil {
		discoverer = discover.New(discover.Options{})
	}

	st, err := store.Open(ctx, cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()
	if deps.Now != nil {
		st.SetClock(deps.Now)
	}
	if err := reconcileAdminToken(ctx, st, cfg, token); err != nil {
		return err
	}

	chk := &checker.Checker{Store: st, Upstream: discoverer, Actor: "scheduler"}
	svc := scheduler.NewService(st, chk)
	if deps.Now != nil {
		svc.Now = deps.Now
	}
	api := httpapi.New(httpapi.Dependencies{
		Store:      st,
		Checker:    chk,
		Scheduler:  svc,
		Discoverer: discoverer,
		Now:        deps.Now,
	}, httpapi.Config{
		PublicURL:     cfg.PublicURL,
		SecureCookies: cfg.SecureCookies,
		SessionTTL:    cfg.SessionTTL,
		StaticFS:      staticFS,
		Logger:        logger,
	})
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	listener, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.Addr, err)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	sched := &scheduler.Scheduler{
		Interval: cfg.CheckInterval,
		Timeout:  cfg.Timeout,
		Service:  svc,
		After:    deps.After,
	}
	schedDone := make(chan struct{})
	go func() {
		defer close(schedDone)
		_ = sched.Run(runCtx)
	}()

	serveErr := make(chan error, 1)
	go func() {
		err := srv.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		serveErr <- err
	}()
	logger.Info("ces-server listening", "addr", listener.Addr().String(), "version", serverVersion)

	select {
	case <-ctx.Done():
		shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
		_ = srv.Shutdown(shutdownCtx)
		cancelShutdown()
		cancel()
		<-schedDone
		svc.Wait()
		return nil
	case err := <-serveErr:
		cancel()
		<-schedDone
		svc.Wait()
		return err
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := runCLI(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "ces-server:", err)
		os.Exit(1)
	}
}

func runCLI(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	cmd := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd = args[0]
		args = args[1:]
	}
	defaults, err := config.ApplyEnv(config.Default(), os.Getenv)
	if err != nil {
		return err
	}
	switch cmd {
	case "init":
		fs := flag.NewFlagSet("init", flag.ContinueOnError)
		fs.SetOutput(stderr)
		db := fs.String("db", defaults.DBPath, "SQLite database path")
		tokenFile := fs.String("admin-token-file", defaults.AdminTokenFile, "path to write the admin token (mode 0600)")
		if err := fs.Parse(args); err != nil {
			return err
		}
		cfg := defaults
		cfg.DBPath = *db
		cfg.AdminTokenFile = *tokenFile
		token, err := initServer(ctx, cfg)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "initialized ces-server\nadmin token written to %s (mode 0600):\n%s\n", cfg.AdminTokenFile, token)
		return nil
	case "serve":
		fs := flag.NewFlagSet("serve", flag.ContinueOnError)
		fs.SetOutput(stderr)
		addr := fs.String("addr", defaults.Addr, "listen address")
		db := fs.String("db", defaults.DBPath, "SQLite database path")
		tokenFile := fs.String("admin-token-file", defaults.AdminTokenFile, "admin token file (mode 0600)")
		publicURL := fs.String("public-url", defaults.PublicURL, "public URL used for secure cookie decisions")
		checkInterval := fs.Duration("check-interval", defaults.CheckInterval, "upstream version check interval")
		timeout := fs.Duration("sync-timeout", defaults.Timeout, "pending sync timeout")
		secure := fs.Bool("secure-cookies", defaults.SecureCookies, "force Secure cookies")
		if err := fs.Parse(args); err != nil {
			return err
		}
		cfg := defaults
		cfg.Addr = *addr
		cfg.DBPath = *db
		cfg.AdminTokenFile = *tokenFile
		cfg.PublicURL = *publicURL
		cfg.CheckInterval = *checkInterval
		cfg.Timeout = *timeout
		cfg.SecureCookies = *secure
		return Run(ctx, cfg, Dependencies{})
	case "version":
		fmt.Fprintln(stdout, serverVersion)
		return nil
	default:
		return fmt.Errorf("unknown command %q (supported: serve, init)", cmd)
	}
}
