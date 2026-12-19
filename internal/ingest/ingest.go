// SPDX-License-Identifier: AGPL-3.0-only

// Package ingest turns decoded usage into priced events and hands them to
// storage. Wire formats live in otlp.go (OpenTelemetry) and native.go (plain
// JSON).
package ingest

import (
	"context"
	"fmt"
	"time"

	"github.com/aixart12/tokenhaus/internal/cost"
	"github.com/aixart12/tokenhaus/internal/model"
	"github.com/aixart12/tokenhaus/internal/normalize"
	"github.com/aixart12/tokenhaus/internal/pricebook"
)

// MaxBatch is the most events accepted in one call.
const MaxBatch = 5000

// Writer stores events. Writes must be idempotent on EventID.
type Writer interface {
	WriteUsage(ctx context.Context, batch []model.UsageEvent) error
	WriteGPUSamples(ctx context.Context, batch []model.GPUSample) error
}

// Service validates, prices and stores usage.
type Service struct {
	Prices *pricebook.Book
	Store  Writer
	Now    func() time.Time // nil means time.Now
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Usage normalises raws, prices them and writes them. If any event is
// invalid, nothing is written and the error names its index.
func (s *Service) Usage(ctx context.Context, raws []normalize.Raw) error {
	if len(raws) > MaxBatch {
		return fmt.Errorf("%w: batch has %d events, limit is %d", normalize.ErrInvalid, len(raws), MaxBatch)
	}
	now := s.now()
	events := make([]model.UsageEvent, 0, len(raws))
	for i, r := range raws {
		e, err := normalize.Usage(r, now)
		if err != nil {
			return fmt.Errorf("event %d: %w", i, err)
		}
		events = append(events, s.price(e))
	}
	if len(events) == 0 {
		return nil
	}
	if err := s.Store.WriteUsage(ctx, events); err != nil {
		return fmt.Errorf("write usage: %w", err)
	}
	return nil
}

// UsageLenient is Usage for sources such as OpenTelemetry exporters, which
// cannot fix one bad span: invalid events are dropped and counted, and the
// rest are written. The returned error is set only when the write fails.
func (s *Service) UsageLenient(ctx context.Context, raws []normalize.Raw) (rejected int, err error) {
	now := s.now()
	events := make([]model.UsageEvent, 0, len(raws))
	for _, r := range raws {
		e, err := normalize.Usage(r, now)
		if err != nil {
			rejected++
			continue
		}
		events = append(events, s.price(e))
	}
	for start := 0; start < len(events); start += MaxBatch {
		end := min(start+MaxBatch, len(events))
		if err := s.Store.WriteUsage(ctx, events[start:end]); err != nil {
			return rejected, fmt.Errorf("write usage: %w", err)
		}
	}
	return rejected, nil
}

// GPUSamples validates and writes GPU scrapes, all or nothing.
func (s *Service) GPUSamples(ctx context.Context, samples []model.GPUSample) error {
	if len(samples) > MaxBatch {
		return fmt.Errorf("%w: batch has %d samples, limit is %d", normalize.ErrInvalid, len(samples), MaxBatch)
	}
	now := s.now()
	out := make([]model.GPUSample, 0, len(samples))
	for i, smp := range samples {
		v, err := normalize.GPUSample(smp, now)
		if err != nil {
			return fmt.Errorf("sample %d: %w", i, err)
		}
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil
	}
	if err := s.Store.WriteGPUSamples(ctx, out); err != nil {
		return fmt.Errorf("write gpu samples: %w", err)
	}
	return nil
}

// price fills APICost for API models. Self-hosted requests and models with
// no price are left nil: the first is costed by GPU attribution, the second
// shows as unknown cost rather than a silent zero.
func (s *Service) price(e model.UsageEvent) model.UsageEvent {
	if e.SelfHosted() || s.Prices == nil {
		return e
	}
	p, ok := s.Prices.TokenPrice(e.Provider, e.Model, e.Time)
	if !ok {
		return e
	}
	var cached *cost.MicroUSD
	if p.CachedPerMTok != nil {
		c := cost.MicroUSD(*p.CachedPerMTok)
		cached = &c
	}
	c, err := cost.RequestCost(cost.Price{
		InputPerMTok:  cost.MicroUSD(p.InputPerMTok),
		OutputPerMTok: cost.MicroUSD(p.OutputPerMTok),
	}, cached, e.InputTokens, e.CachedTokens, e.OutputTokens)
	if err != nil {
		return e // inputs were validated; an overflow leaves the cost unknown
	}
	v, id := int64(c), p.ID
	e.APICost, e.PriceID = &v, &id
	return e
}
