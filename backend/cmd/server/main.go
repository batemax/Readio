package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"readio/backend/internal/app"
	"readio/backend/internal/auth"
	"readio/backend/internal/config"
	"readio/backend/internal/fetcher"
	"readio/backend/internal/httpapi"
	"readio/backend/internal/storage"
)

func main() {
	if err := run(); err != nil {
		log.Printf("Readio failed: %v", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	startupCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	store, err := storage.Open(startupCtx, cfg.DBDriver, cfg.SQLitePath, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	if err := store.Migrate(startupCtx); err != nil {
		return err
	}
	box, err := auth.NewBox(cfg.AppSecret)
	if err != nil {
		return err
	}
	fetcherClient := fetcher.New(cfg.FetchTimeout, cfg.MaxResponseBytes, cfg.MaxRedirects, cfg.AllowUnsafeLocalFetch)
	application := app.New(store, fetcherClient, box, cfg, log.Default())
	if err := application.Start(ctx); err != nil {
		return err
	}
	manager, err := auth.NewManager(cfg.AdminPassword, store, cfg.SessionTTL)
	if err != nil {
		return err
	}
	api := httpapi.NewServer(application, manager, cfg, log.Default())

	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer shutdownCancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("graceful shutdown: %v", err)
			_ = server.Close()
		}
	}()

	log.Printf("Readio listening on %s (database: %s)", cfg.HTTPAddr, cfg.DBDriver)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		application.Stop()
		return err
	}
	application.Stop()
	<-shutdownDone
	log.Printf("Readio stopped")
	return nil
}
