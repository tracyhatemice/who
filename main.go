package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/tracyhatemice/who/internal/auth"
	"github.com/tracyhatemice/who/internal/storage"
	"github.com/tracyhatemice/who/ui"
)

const (
	defaultPort             = "80"
	defaultDataDir          = "./data"
	retentionInterval       = 1 * time.Hour
	readHeaderTimeout       = 10 * time.Second
	gracefulShutdownTimeout = 5 * time.Second
)

// RuntimeOptions holds the resolved CLI flags and WHO_* environment configuration.
type RuntimeOptions struct {
	Port              string
	Verbose           bool
	ConfigPath        string
	DataDir           string
	BasePath          string
	DDNSEndpoint      string
	OIDCIssuer        string
	OIDCClientID      string
	OIDCClientSecret  string
	OIDCRedirectURL   string
	OIDCAllowedEmails []string
	OIDCAllowedSubs   []string
}

func main() {
	opts, err := parseRuntimeOptions(os.Args[1:], os.Getenv)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			var dummy RuntimeOptions
			var basePath, emails, subs string
			newRuntimeFlagSet(os.Stderr, os.Getenv, &dummy, &basePath, &emails, &subs).Usage()
			return
		}
		log.Fatalf("Invalid options: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	runErr := run(ctx, &opts, nil)
	stop()
	if runErr != nil {
		log.Fatalf("Server exited with error: %v", runErr)
	}
}

func parseRuntimeOptions(args []string, getenv func(string) string) (RuntimeOptions, error) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}

	var (
		opts             RuntimeOptions
		rawBasePath      string
		rawAllowedEmails string
		rawAllowedSubs   string
	)

	fset := newRuntimeFlagSet(io.Discard, getenv, &opts, &rawBasePath, &rawAllowedEmails, &rawAllowedSubs)
	if err := fset.Parse(args); err != nil {
		return RuntimeOptions{}, err
	}

	opts.Port = strings.TrimSpace(opts.Port)
	if opts.Port == "" {
		return RuntimeOptions{}, errors.New("port must not be empty")
	}

	opts.ConfigPath = strings.TrimSpace(opts.ConfigPath)
	opts.DataDir = strings.TrimSpace(opts.DataDir)
	if opts.DataDir == "" {
		return RuntimeOptions{}, errors.New("data-dir must not be empty")
	}

	normalizedBase, err := normalizeBasePath(rawBasePath)
	if err != nil {
		return RuntimeOptions{}, err
	}
	opts.BasePath = normalizedBase

	opts.DDNSEndpoint = strings.TrimSpace(opts.DDNSEndpoint)
	opts.OIDCIssuer = strings.TrimSpace(opts.OIDCIssuer)
	opts.OIDCClientID = strings.TrimSpace(opts.OIDCClientID)
	opts.OIDCRedirectURL = strings.TrimSpace(opts.OIDCRedirectURL)
	opts.OIDCAllowedEmails = splitCSV(rawAllowedEmails)
	opts.OIDCAllowedSubs = splitCSV(rawAllowedSubs)

	return opts, nil
}

func newRuntimeFlagSet(
	output io.Writer,
	getenv func(string) string,
	opts *RuntimeOptions,
	rawBasePath, rawAllowedEmails, rawAllowedSubs *string,
) *flag.FlagSet {
	fset := flag.NewFlagSet("who", flag.ContinueOnError)
	fset.SetOutput(output)

	fset.StringVar(&opts.Port, "port", envOrDefault(getenv, "WHO_PORT", defaultPort), "Port number to listen on (env: WHO_PORT)")
	fset.BoolVar(&opts.Verbose, "verbose", parseEnvBool(getenv("WHO_VERBOSE")), "Enable verbose logging (env: WHO_VERBOSE)")
	fset.StringVar(&opts.ConfigPath, "config", strings.TrimSpace(getenv("WHO_CONFIG")), "Optional seed config.json file path (env: WHO_CONFIG)")
	fset.StringVar(&opts.DataDir, "data-dir", envOrDefault(getenv, "WHO_DATA_DIR", defaultDataDir), "Directory holding who.db SQLite database (env: WHO_DATA_DIR)")
	fset.StringVar(rawBasePath, "base-path", strings.TrimSpace(getenv("WHO_BASE_PATH")), "URL prefix for admin UI, /auth/*, and /api/v1/* (env: WHO_BASE_PATH)")
	fset.StringVar(&opts.DDNSEndpoint, "ddns-endpoint", strings.TrimSpace(getenv("WHO_DDNS_ENDPOINT")), "Optional DDNS provider endpoint override (env: WHO_DDNS_ENDPOINT)")
	fset.StringVar(&opts.OIDCIssuer, "oidc-issuer", strings.TrimSpace(getenv("WHO_OIDC_ISSUER")), "OIDC issuer URL (env: WHO_OIDC_ISSUER)")
	fset.StringVar(&opts.OIDCClientID, "oidc-client-id", strings.TrimSpace(getenv("WHO_OIDC_CLIENT_ID")), "OIDC client ID (env: WHO_OIDC_CLIENT_ID)")
	fset.StringVar(&opts.OIDCClientSecret, "oidc-client-secret", getenv("WHO_OIDC_CLIENT_SECRET"), "OIDC client secret (env: WHO_OIDC_CLIENT_SECRET)")
	fset.StringVar(&opts.OIDCRedirectURL, "oidc-redirect-url", strings.TrimSpace(getenv("WHO_OIDC_REDIRECT_URL")), "Explicit OIDC callback URL (env: WHO_OIDC_REDIRECT_URL)")
	fset.StringVar(rawAllowedEmails, "oidc-allowed-emails", getenv("WHO_OIDC_ALLOWED_EMAILS"), "Comma-separated allowed OIDC email claims (env: WHO_OIDC_ALLOWED_EMAILS)")
	fset.StringVar(rawAllowedSubs, "oidc-allowed-subs", getenv("WHO_OIDC_ALLOWED_SUBS"), "Comma-separated allowed OIDC sub claims (env: WHO_OIDC_ALLOWED_SUBS)")

	return fset
}

func envOrDefault(getenv func(string) string, key, fallback string) string {
	if val := strings.TrimSpace(getenv(key)); val != "" {
		return val
	}
	return fallback
}

func parseEnvBool(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func run(ctx context.Context, opts *RuntimeOptions, ready chan<- string) error {
	db, err := storage.Open(opts.DataDir) //nolint:contextcheck // storage.Open runs initial schema migration with its own background context.
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	dbClosed := false
	defer func() {
		if !dbClosed {
			_ = db.Close()
		}
	}()

	if _, seedErr := seedDatabaseFromConfig(ctx, db, opts.ConfigPath); seedErr != nil {
		return seedErr
	}

	accessLogger := NewAccessLogger(db) //nolint:contextcheck // AccessLogger runs a background batch worker until Close(shutdownCtx).
	loggerClosed := false
	defer func() {
		if !loggerClosed {
			_ = accessLogger.Close(context.WithoutCancel(ctx))
		}
	}()

	server, err := initServer(ctx, opts, db, accessLogger)
	if err != nil {
		return err
	}

	spaFS, err := ui.FS()
	if err != nil {
		return fmt.Errorf("load embedded UI: %w", err)
	}
	handler := buildHTTPHandler(server, opts.BasePath, spaFS)

	runRetentionPass(ctx, db)
	workerCtx, cancelWorker := context.WithCancel(ctx)
	retentionDone := startRetentionWorker(workerCtx, db, retentionInterval)
	defer func() {
		cancelWorker()
		<-retentionDone
	}()

	httpSrv := &http.Server{
		Addr:              ":" + opts.Port,
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
	}

	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", httpSrv.Addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", httpSrv.Addr, err)
	}
	log.Printf("Starting up on %s (base-path=%s, oidc=%v)", ln.Addr().String(), basePathDisplay(opts.BasePath), server.auth.Enabled())
	if ready != nil {
		ready <- ln.Addr().String()
	}

	serveErr := serveHTTP(ctx, httpSrv, ln)

	cancelWorker()
	<-retentionDone

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), gracefulShutdownTimeout)
	defer cancel()

	loggerClosed = true
	flushErr := accessLogger.Close(shutdownCtx)
	if flushErr != nil {
		log.Printf("ACCESSLOG: shutdown flush error: %v", flushErr)
	}

	dbClosed = true
	dbErr := db.Close()
	if dbErr != nil {
		log.Printf("STORAGE: close error: %v", dbErr)
	}

	return errors.Join(serveErr, flushErr, dbErr)
}

func initServer(ctx context.Context, opts *RuntimeOptions, db *storage.DB, accessLogger *AccessLogger) (*Server, error) {
	if (opts.OIDCIssuer == "") != (opts.OIDCClientID == "") {
		log.Printf("AUTH: warning: both --oidc-issuer and --oidc-client-id must be set to enable OIDC; admin UI remains locked")
	}

	authMgr, err := auth.NewManager(auth.Config{
		Issuer:        opts.OIDCIssuer,
		ClientID:      opts.OIDCClientID,
		ClientSecret:  opts.OIDCClientSecret,
		RedirectURL:   opts.OIDCRedirectURL,
		BasePath:      opts.BasePath,
		AllowedEmails: opts.OIDCAllowedEmails,
		AllowedSubs:   opts.OIDCAllowedSubs,
	}, db, getClientIP)
	if err != nil {
		return nil, fmt.Errorf("init auth manager: %w", err)
	}

	server := &Server{
		db:           db,
		store:        NewStore(),
		accessLog:    accessLogger,
		auth:         authMgr,
		ddnsEndpoint: opts.DDNSEndpoint,
		verbose:      opts.Verbose,
	}
	if err := server.ReloadFromDB(ctx); err != nil {
		return nil, fmt.Errorf("reload runtime configuration: %w", err)
	}
	server.writeAllTouchFiles()

	return server, nil
}

func seedDatabaseFromConfig(ctx context.Context, db *storage.DB, configPath string) (bool, error) {
	cleanPath := strings.TrimSpace(configPath)
	if cleanPath == "" {
		return false, nil
	}

	data, err := os.ReadFile(cleanPath)
	if errors.Is(err, fs.ErrNotExist) {
		log.Printf("CONFIG: seed file %s not found; continuing without initial seed", cleanPath)
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read seed config %s: %w", cleanPath, err)
	}

	var payload storage.BackupPayload
	if unmarshalErr := json.Unmarshal(data, &payload); unmarshalErr != nil {
		return false, fmt.Errorf("parse seed config %s: %w", cleanPath, unmarshalErr)
	}

	seeded, err := db.SeedIfEmpty(ctx, payload)
	if err != nil {
		return false, fmt.Errorf("seed database from %s: %w", cleanPath, err)
	}
	if seeded {
		log.Printf("CONFIG: seeded SQLite database from %s", cleanPath)
	}
	return seeded, nil
}

func startRetentionWorker(ctx context.Context, db *storage.DB, interval time.Duration) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				runRetentionPass(ctx, db)
			}
		}
	}()
	return done
}

func runRetentionPass(ctx context.Context, db *storage.DB) {
	if db == nil {
		return
	}

	settings, err := db.GetSettings(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("RETENTION: failed to load settings: %v", err)
		}
		return
	}

	pruneRes, err := db.PruneLogs(ctx, settings)
	if err != nil && ctx.Err() == nil {
		log.Printf("RETENTION: failed to prune logs: %v", err)
	}

	expiredSessions, err := db.PruneExpiredSessions(ctx)
	if err != nil && ctx.Err() == nil {
		log.Printf("RETENTION: failed to prune expired sessions: %v", err)
	}

	if pruneRes.AccessDeleted > 0 || pruneRes.AuditDeleted > 0 || pruneRes.HistoryDeleted > 0 || expiredSessions > 0 {
		log.Printf(
			"RETENTION: pruned access=%d audit=%d history=%d sessions=%d",
			pruneRes.AccessDeleted,
			pruneRes.AuditDeleted,
			pruneRes.HistoryDeleted,
			expiredSessions,
		)
	}
}

func serveHTTP(ctx context.Context, httpSrv *http.Server, ln net.Listener) error {
	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		log.Printf("Shutdown signal received; draining HTTP server...")
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), gracefulShutdownTimeout)
		defer cancel()

		shutdownErr := httpSrv.Shutdown(shutdownCtx)
		if shutdownErr != nil {
			log.Printf("HTTP: shutdown error: %v", shutdownErr)
		}
		serveErr := <-errCh
		return errors.Join(serveErr, shutdownErr)
	}
}

func basePathDisplay(basePath string) string {
	if basePath == "" {
		return "/"
	}
	return basePath
}
