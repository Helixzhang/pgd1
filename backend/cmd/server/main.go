// Command server serves the lawyer-appointment API on top of Cloudflare D1 or
// PostgreSQL. Which one is a deploy-time decision: BACKEND=d1 or BACKEND=pg.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"cnb.cool/114514n/D1Driver/d1sql"
	"github.com/Helixzhang/pgd1/backend/internal/api"
	"github.com/Helixzhang/pgd1/backend/internal/store"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	level := slog.LevelInfo
	if os.Getenv("LOG_LEVEL") == "debug" {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
	log := slog.Default()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := load(log)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, cfg.store)
	if err != nil {
		return err
	}
	defer func() {
		if err := st.Close(); err != nil {
			log.Error("close store", "err", err)
		}
	}()

	pingCtx, cancelPing := context.WithTimeout(ctx, 30*time.Second)
	defer cancelPing()
	cfg.api.Store = st
	if err := st.Ping(pingCtx); err != nil {
		return fmt.Errorf("backend %s unreachable: %w", st.Backend(), err)
	}
	if cfg.migrate {
		if err := st.ApplySchema(ctx, cfg.schemaPath); err != nil {
			return err
		}
		log.Info("schema applied", "file", cfg.schemaPath)
	}
	if cfg.seed {
		if err := st.ApplySchema(ctx, cfg.seedPath); err != nil {
			return err
		}
		log.Info("seed applied", "file", cfg.seedPath)
	}

	srv := &http.Server{
		Addr:              cfg.addr,
		Handler:           api.New(cfg.api),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	srvErrs := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.addr, "backend", st.Backend(),
			"slot_minutes", cfg.api.SlotMinutes, "book_window_days", cfg.api.BookWindowDays)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			srvErrs <- err
		}
	}()

	select {
	case err := <-srvErrs:
		return err
	case <-ctx.Done():
		log.Info("shutting down")
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

type config struct {
	addr       string
	store      store.Config
	api        api.Config
	schemaPath string
	seedPath   string
	migrate    bool
	seed       bool
}

func load(log *slog.Logger) (config, error) {
	var cfg config
	cfg.addr = env("LISTEN_ADDR", ":8080")
	dir := env("MIGRATIONS_DIR", "migrations")
	cfg.migrate = env("MIGRATE", "0") == "1"
	cfg.seed = env("SEED", "0") == "1"

	switch backend := env("BACKEND", "d1"); backend {
	case "d1":
		d1cfg := &d1sql.Config{
			AccountID:  os.Getenv("D1_ACCOUNT_ID"),
			APIToken:   os.Getenv("D1_API_TOKEN"),
			DatabaseID: os.Getenv("D1_DATABASE_ID"),
			APIURL:     os.Getenv("D1_API_URL"),
		}
		cfg.store.D1 = d1cfg
		cfg.schemaPath = dir + "/d1.sql"
	case "pg":
		cfg.store.PGDSN = os.Getenv("PG_DSN")
		cfg.schemaPath = dir + "/pg.sql"
	default:
		return cfg, fmt.Errorf("BACKEND must be d1 or pg, got %q", backend)
	}
	cfg.seedPath = dir + "/seed.sql"

	tokens, err := api.TokensFromEnv(os.Getenv("APP_TOKENS"))
	if err != nil {
		return cfg, err
	}
	offset := int64(envInt("TZ_OFFSET_MIN", 480))
	cfg.api = api.Config{
		Store:          nil, // set by run once the store is open
		Tokens:         tokens,
		Location:       time.FixedZone("local", int(offset*60)),
		SlotOpenHour:   envInt("SLOT_OPEN_HOUR", 9),
		SlotCloseHour:  envInt("SLOT_CLOSE_HOUR", 18),
		SlotMinutes:    envInt("SLOT_MINUTES", 60),
		BookWindowDays: envInt("BOOK_WINDOW_DAYS", 90),
		Log:            log,
	}
	return cfg, nil
}

func env(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func envInt(name string, def int) int {
	raw := os.Getenv(name)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return n
}
