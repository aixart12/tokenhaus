// SPDX-License-Identifier: AGPL-3.0-only

// Command tokenhaus runs the Tokenhaus service.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/aixart12/tokenhaus/internal/api"
	"github.com/aixart12/tokenhaus/internal/attribution"
	"github.com/aixart12/tokenhaus/internal/config"
	"github.com/aixart12/tokenhaus/internal/ingest"
	"github.com/aixart12/tokenhaus/internal/pricebook"
	"github.com/aixart12/tokenhaus/internal/store/postgres"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("tokenhaus stopped", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.FromEnv(nil)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		return err
	}
	seed, err := pricebook.Seed()
	if err != nil {
		return err
	}
	if err := st.SeedTokenPrices(ctx, seed); err != nil {
		return err
	}
	book := pricebook.New(nil, nil)
	if err := api.ReloadPrices(ctx, st, book); err != nil {
		return fmt.Errorf("load prices: %w", err)
	}

	srv := &api.Server{
		Store:  st,
		Ingest: &ingest.Service{Prices: book, Store: st},
		Prices: book,
		APIKey: cfg.APIKey,
		Logger: logger,
	}
	httpSrv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
	}
	job := &attribution.Job{
		Store:    st,
		Rate:     rateFunc(book),
		Lateness: cfg.AttributionLateness,
		Logger:   logger,
	}

	var wg sync.WaitGroup
	errc := make(chan error, 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		runAttribution(ctx, job, cfg.AttributionInterval, logger)
	}()
	go func() {
		logger.Info("tokenhaus listening", "addr", cfg.Listen, "auth", cfg.APIKey != "")
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
	}()

	select {
	case <-ctx.Done():
	case err := <-errc:
		stop()
		wg.Wait()
		return fmt.Errorf("http server: %w", err)
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	err = httpSrv.Shutdown(shutdownCtx)
	wg.Wait()
	logger.Info("tokenhaus stopped cleanly")
	return err
}

func rateFunc(book *pricebook.Book) attribution.RateFunc {
	return func(gpu, node string, t time.Time) (int64, bool) {
		r, ok := book.GPURate(gpu, node, t)
		return r.PerHourMUSD, ok
	}
}

// runAttribution runs the job on a ticker until ctx is canceled.
func runAttribution(ctx context.Context, job *attribution.Job, every time.Duration, logger *slog.Logger) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		n, err := job.Run(ctx, time.Now())
		if err != nil && ctx.Err() == nil {
			logger.Error("attribution run failed", "err", err)
		} else if n > 0 {
			logger.Info("attribution run", "windows", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
