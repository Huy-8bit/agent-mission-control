// Command amc-server is the control plane of Mission Control.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"missioncontrol/internal/config"
	"missioncontrol/internal/disk"
	"missioncontrol/internal/ingest"
	"missioncontrol/internal/live"
	"missioncontrol/internal/server"
	"missioncontrol/internal/store"
	"missioncontrol/internal/version"
)

const usage = `amc-server: control plane of Mission Control

  amc-server [serve]                      apply migrations and run the server
  amc-server migrate                      apply migrations and stop
  amc-server login-link                   print a one-time link that signs in as admin
  amc-server token create -name N -role R [-workspace ID]
                                          print a new token (admin, viewer, collector, mcp)
  amc-server replay [-allow-partial]      rebuild derived tables; stop the server first
  amc-server version

Configuration comes from AMC_* environment variables. See docs/setup.md.
`

func main() {
	time.Local = time.UTC // times go out in one zone, whatever the machine is set to
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "amc-server:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cmd := "serve"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "version", "--version", "-v":
		fmt.Println(version.Version)
		return nil
	case "help", "--help", "-h":
		fmt.Print(usage)
		return nil
	case "serve", "migrate", "login-link", "token", "replay", "healthcheck":
	default:
		return fmt.Errorf("unknown command %q\n\n%s", cmd, usage)
	}
	if cmd == "healthcheck" { // for the container, which has no shell tools
		c := http.Client{Timeout: 3 * time.Second}
		res, err := c.Get("http://127.0.0.1:7410/healthz")
		if err != nil {
			return err
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			return errors.New(res.Status)
		}
		return nil
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	var level slog.Level
	if err := level.UnmarshalText([]byte(cfg.LogLevel)); err != nil {
		return errors.New("AMC_LOG_LEVEL must be debug, info, warn or error")
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := store.Open(ctx, cfg.DatabaseURL, cfg.MaxConns)
	if err != nil {
		return err
	}
	defer pool.Close()

	switch cmd {
	case "serve":
		return serve(ctx, cfg, pool, log)
	case "migrate":
		v, err := store.Migrate(ctx, pool)
		if err == nil {
			fmt.Println("schema version", v)
		}
		return err
	case "login-link":
		_, link, exp, err := server.CreateLoginCode(ctx, pool, cfg.PublicURL.String())
		if err == nil {
			fmt.Printf("%s\nIt works once, for the next %d minutes.\n", link, int(time.Until(exp).Round(time.Minute).Minutes()))
		}
		return err
	case "token":
		return token(ctx, args, pool)
	case "replay":
		fs := flag.NewFlagSet("replay", flag.ContinueOnError)
		partial := fs.Bool("allow-partial", false, "replay although retention removed old events")
		if err := fs.Parse(args); err != nil {
			return err
		}
		unlock, err := store.LockServer(ctx, pool)
		if err != nil {
			return err
		}
		defer unlock()
		start := time.Now()
		n, err := ingest.Replay(ctx, pool, *partial)
		if err == nil {
			fmt.Printf("replayed %d events in %s\n", n, time.Since(start).Round(time.Millisecond))
		}
		return err
	}
	return nil
}

func token(ctx context.Context, args []string, pool *pgxpool.Pool) error {
	if len(args) == 0 || args[0] != "create" {
		return errors.New("use: amc-server token create -name N -role R")
	}
	fs := flag.NewFlagSet("token create", flag.ContinueOnError)
	name := fs.String("name", "", "what the token is for")
	role := fs.String("role", "", "admin, viewer, collector or mcp")
	workspace := fs.String("workspace", "", "workspace ID, for mcp tokens")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	var ws *uuid.UUID
	if *workspace != "" {
		id, err := uuid.Parse(*workspace)
		if err != nil {
			return errors.New("-workspace must be a UUID")
		}
		ws = &id
	}
	_, secret, err := server.CreateToken(ctx, pool, *name, *role, ws)
	if err == nil {
		fmt.Println(secret)
	}
	return err
}

func serve(ctx context.Context, cfg config.Server, pool *pgxpool.Pool, log *slog.Logger) error {
	unlock, err := store.LockServer(ctx, pool)
	if err != nil {
		return err
	}
	defer unlock()
	schema, err := store.Migrate(ctx, pool)
	if err != nil {
		return err
	}
	if cfg.DataDir != "" { // the container has no folder for temporary files
		if err := disk.UseTemp(filepath.Join(cfg.DataDir, "tmp")); err != nil {
			log.Error("large files cannot be looked at", "error", err)
		}
	}
	hub := live.NewHub()
	in := ingest.New(pool, hub, log)
	// The writer stops after the HTTP server, so that accepted requests are stored.
	writer, stopWriter := context.WithCancel(context.WithoutCancel(ctx))
	defer stopWriter()
	go in.Run(writer)
	closing, endPolls := context.WithCancel(context.WithoutCancel(ctx))
	defer endPolls()
	s := server.New(closing, cfg, pool, in, hub, log, schema)
	workers := make(chan struct{})
	go func() { s.RunWorkers(ctx); close(workers) }()
	h := &http.Server{Addr: cfg.Addr, Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second}
	failed := make(chan error, 1)
	go func() { failed <- h.ListenAndServe() }()
	log.Info("server started", "version", version.Version, "addr", cfg.Addr, "url", cfg.PublicURL.String(), "schema", schema)
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	endPolls()
	sctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	err = h.Shutdown(sctx)
	<-workers
	stopWriter()
	select {
	case <-in.Done():
	case <-sctx.Done():
	}
	return err
}
