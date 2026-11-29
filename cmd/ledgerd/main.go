package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ahmedtaha1029/tally/internal/api"
	"github.com/ahmedtaha1029/tally/internal/config"
	"github.com/ahmedtaha1029/tally/internal/db"
	"github.com/ahmedtaha1029/tally/internal/store"
)

func newLogger() *slog.Logger {
	var level slog.Level                                    // the zero value is Info
	_ = level.UnmarshalText([]byte(os.Getenv("LOG_LEVEL"))) // "debug", "warn", "error"; bad values are ignored
	opts := &slog.HandlerOptions{Level: level}

	if os.Getenv("LOG_FORMAT") == "json" {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}

func main() {
	slog.SetDefault(newLogger())

	conf := config.LoadConfig()
	conn, err := db.ConnectDb(conf.DBDSN)
	if err != nil {
		slog.Error("failed to connect to db", "err", err)
		os.Exit(1)
	}
	defer conn.Close()

	handler := api.RequestLogger(api.New(store.New(conn)).Routes())

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		slog.Info("listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server error", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("shutdown error", "err", err)
	}
}