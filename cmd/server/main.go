// Command server runs the tic-tac-toe HTTP server.
//
// Environment: ADDR (:8080), DB_PATH (data/ttt.db), COOKIE_SECURE (true|unset),
// LOG_LEVEL (debug|info|warn|error, default info), LOG_FORMAT (text|json, default text).
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/AlexxxTr/agentic-tic-tac-toe/internal/server"
	"github.com/AlexxxTr/agentic-tic-tac-toe/internal/store"
)

func main() {
	logger, err := newLogger(os.Stdout, os.Getenv("LOG_LEVEL"), os.Getenv("LOG_FORMAT"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "invalid logging configuration:", err)
		os.Exit(1)
	}
	if err := run(logger); err != nil {
		logger.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = ":8080"
	}

	dbPath := os.Getenv("DB_PATH")
	if dbPath == "" {
		dbPath = "data/ttt.db"
	}

	cookieSecure := os.Getenv("COOKIE_SECURE") == "true"
	logger.Info("starting",
		"addr", addr,
		"db", dbPath,
		"cookie_secure", cookieSecure,
		"cleanup_interval", server.DefaultCleanupInterval.String(),
		"idle_timeout", server.DefaultIdleTimeout.String(),
		"log_level", cmp.Or(strings.ToLower(os.Getenv("LOG_LEVEL")), "info"),
		"log_format", cmp.Or(strings.ToLower(os.Getenv("LOG_FORMAT")), "text"),
		"version", buildVersion(),
		"go_version", runtime.Version(),
	)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	app := server.New(logger, st, server.Options{
		CookieSecure: cookieSecure,
	})
	defer app.Close()

	srv := &http.Server{
		Addr:              addr,
		Handler:           app,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second, // websockets lift these per connection
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", addr, "db", dbPath)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	logger.Info("shutting down")
	err = srv.Shutdown(shutdownCtx)
	app.Close() // waits for websocket handlers, so their disconnect lines come first
	logger.Info("stopped")
	return err
}
