// firmware-hub lists, stores and serves firmware builds of the STM32 oscilloscope.
//
//	firmware-hub           run the web server (and the GitHub release sync, if SYNC_REPO is set)
//	firmware-hub migrate   apply database migrations and exit (run as a pre-deploy Job)
//
// Environment:
//
//	PORT           listen port (default 8080)
//	DATABASE_URL   Postgres URL; if empty, an in-memory store is used (local dev only)
//	UPLOAD_TOKEN   bearer token that allows POST /api/builds
//	SYNC_REPO      GitHub repo whose "fw-*" releases are imported, e.g. you/shipyard
//	SYNC_INTERVAL  how often to sync (default 5m)
//	GITHUB_TOKEN   optional, raises the GitHub API rate limit
//	FAIL_RATE      0..1, fraction of requests that fail on purpose (canary demo)
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

var version = "dev" // set at build time with -ldflags "-X main.version=..."

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var store Store
	if url := os.Getenv("DATABASE_URL"); url != "" {
		pg, err := NewPGStore(ctx, url)
		if err != nil {
			return err
		}
		defer pg.Close()
		if len(os.Args) > 1 && os.Args[1] == "migrate" {
			applied, err := pg.Migrate(ctx)
			log.Info("migrations done", "applied", applied)
			return err
		}
		store = pg
	} else {
		if len(os.Args) > 1 && os.Args[1] == "migrate" {
			return errors.New("migrate needs DATABASE_URL")
		}
		log.Warn("DATABASE_URL not set, using in-memory store (data is lost on restart)")
		store = NewMemStore()
	}

	failRate, _ := strconv.ParseFloat(os.Getenv("FAIL_RATE"), 64)
	srv := NewServer(Config{
		Version:     version,
		UploadToken: os.Getenv("UPLOAD_TOKEN"),
		FailRate:    failRate,
	}, store, log)

	if repo := os.Getenv("SYNC_REPO"); repo != "" {
		interval, err := time.ParseDuration(envOr("SYNC_INTERVAL", "5m"))
		if err != nil {
			return err
		}
		y := &Syncer{Server: srv, Repo: repo, Token: os.Getenv("GITHUB_TOKEN"),
			APIBase: "https://api.github.com", Client: &http.Client{Timeout: 30 * time.Second}, Interval: interval}
		go y.Run(ctx)
	}

	httpSrv := &http.Server{
		Addr:              ":" + envOr("PORT", "8080"),
		Handler:           srv.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		httpSrv.Shutdown(shutdownCtx) // drain in-flight requests on SIGTERM (rolling deploys)
	}()
	log.Info("listening", "addr", httpSrv.Addr, "version", version, "fail_rate", failRate)
	if err := httpSrv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
