package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	gosync "sync"
	"syscall"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/zoranstankovic/gohunt/internal/application"
	"github.com/zoranstankovic/gohunt/internal/auth"
	"github.com/zoranstankovic/gohunt/internal/company"
	"github.com/zoranstankovic/gohunt/internal/config"
	"github.com/zoranstankovic/gohunt/internal/dashboard"
	"github.com/zoranstankovic/gohunt/internal/db"
	"github.com/zoranstankovic/gohunt/internal/jobposting"
	"github.com/zoranstankovic/gohunt/internal/jobsource/arbeitsagentur"
	"github.com/zoranstankovic/gohunt/internal/savedsearch"
	"github.com/zoranstankovic/gohunt/internal/server"
	workersync "github.com/zoranstankovic/gohunt/internal/sync"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	if err := run(logger); err != nil {
		logger.Error("application exited with error", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := db.MigrateUp(ctx, pool); err != nil {
		return err
	}

	authStore := auth.NewPostgresStore(pool)
	authService := auth.NewService(authStore, 0)
	companyStore := company.NewPostgresStore(pool)
	companyService := company.NewService(companyStore)
	aaClient := arbeitsagentur.NewClient()
	postingStore := jobposting.NewPostgresStore(pool)
	postingService := jobposting.NewService(postingStore, companyService, aaClient)
	applicationStore := application.NewPostgresStore(pool)
	applicationService := application.NewService(applicationStore, companyService, postingService)
	savedSearchStore := savedsearch.NewPostgresStore(pool)
	savedSearchService := savedsearch.NewService(savedSearchStore)
	syncWorker := workersync.NewWorker(savedSearchStore, postingService, workersync.WithLogger(logger))
	dashboardStore := dashboard.NewPostgresStore(pool)
	dashboardService := dashboard.NewService(dashboardStore)

	e := server.New(server.Dependencies{
		Pinger:        pool,
		Auth:          authService,
		Companies:     companyService,
		JobPostings:   postingService,
		Applications:  applicationService,
		SavedSearches: savedSearchService,
		Syncer:        syncWorker,
		Dashboard:     dashboardService,
		StaticFS:      os.DirFS("web/static"),
		SecureCookies: cfg.Env == "production",
	})

	workerCtx, cancelWorker := context.WithCancel(ctx)
	var workerWG gosync.WaitGroup
	workerWG.Add(1)
	go func() {
		defer workerWG.Done()
		syncWorker.Run(workerCtx)
	}()
	defer func() {
		cancelWorker()
		workerWG.Wait()
	}()

	sc := echo.StartConfig{
		Address:         ":" + cfg.Port,
		HideBanner:      true,
		GracefulTimeout: 10 * time.Second,
	}

	logger.Info("starting GoHunt server", "port", cfg.Port, "env", cfg.Env)
	if err := sc.Start(ctx, e); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	logger.Info("server stopped cleanly")
	return nil
}
