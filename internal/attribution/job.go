// SPDX-License-Identifier: AGPL-3.0-only

package attribution

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/aixart12/tokenhaus/internal/model"
)

// Store is what the job needs from storage.
type Store interface {
	// WithLock runs fn while holding the attribution lock. It returns
	// false without running fn if another runner holds the lock.
	WithLock(ctx context.Context, fn func(context.Context) error) (bool, error)
	// Watermark returns the start of the first window that is not final.
	Watermark(ctx context.Context) (time.Time, bool, error)
	EarliestGPUSample(ctx context.Context) (time.Time, bool, error)
	GPUInWindow(ctx context.Context, from, to time.Time) ([]model.GPUSample, error)
	SelfHostedUsageInWindow(ctx context.Context, from, to time.Time) ([]model.UsageEvent, error)
	// ReplaceAllocations deletes and rewrites one window and advances the
	// watermark past it, in one transaction.
	ReplaceAllocations(ctx context.Context, window time.Time, rows []model.Allocation) error
}

// Job runs attribution over every closed window it has not done yet.
type Job struct {
	Store    Store
	Rate     RateFunc
	Lateness time.Duration // wait this long after a window ends; default 3m
	MaxRun   int           // most windows per run; default 1440 (one day)
	Logger   *slog.Logger
}

// Run processes closed windows up to now minus the lateness allowance and
// returns how many windows it wrote.
func (j *Job) Run(ctx context.Context, now time.Time) (int, error) {
	done := 0
	_, err := j.Store.WithLock(ctx, func(ctx context.Context) error {
		var err error
		done, err = j.run(ctx, now)
		return err
	})
	return done, err
}

func (j *Job) run(ctx context.Context, now time.Time) (int, error) {
	lateness, maxRun := j.Lateness, j.MaxRun
	if lateness == 0 {
		lateness = 3 * time.Minute
	}
	if maxRun == 0 {
		maxRun = 1440
	}
	start, ok, err := j.Store.Watermark(ctx)
	if err != nil {
		return 0, fmt.Errorf("read watermark: %w", err)
	}
	if !ok {
		start, ok, err = j.Store.EarliestGPUSample(ctx)
		if err != nil {
			return 0, fmt.Errorf("find earliest gpu sample: %w", err)
		}
		if !ok {
			return 0, nil // nothing to attribute yet
		}
	}
	start = start.UTC().Truncate(WindowSize)
	limit := now.Add(-lateness)

	n := 0
	for ; n < maxRun && !start.Add(WindowSize).After(limit); n++ {
		end := start.Add(WindowSize)
		samples, err := j.Store.GPUInWindow(ctx, start, end)
		if err != nil {
			return n, fmt.Errorf("load gpu samples for %s: %w", start, err)
		}
		events, err := j.Store.SelfHostedUsageInWindow(ctx, start, end)
		if err != nil {
			return n, fmt.Errorf("load usage for %s: %w", start, err)
		}
		rows, gaps := Window(start, samples, events, j.Rate)
		for _, g := range gaps {
			j.log().Warn("gpu cost unknown", "window", start, "gpu", g.GPUUUID, "reason", g.Reason)
		}
		if err := j.Store.ReplaceAllocations(ctx, start, rows); err != nil {
			return n, fmt.Errorf("write window %s: %w", start, err)
		}
		start = end
	}
	return n, nil
}

func (j *Job) log() *slog.Logger {
	if j.Logger != nil {
		return j.Logger
	}
	return slog.Default()
}
