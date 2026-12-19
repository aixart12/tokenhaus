// SPDX-License-Identifier: AGPL-3.0-only

// Package pricebook finds the token price or GPU rate that was valid at a
// given time. Prices are versioned: a change adds a row with a later
// valid_from, so historic costs never move.
package pricebook

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/aixart12/tokenhaus/internal/model"
)

//go:embed seed/prices.json
var seedJSON []byte

type seedFile struct {
	Prices []struct {
		Provider      string    `json:"provider"`
		Model         string    `json:"model"`
		InputPerMTok  int64     `json:"input_per_mtok"`
		OutputPerMTok int64     `json:"output_per_mtok"`
		CachedPerMTok *int64    `json:"cached_per_mtok"`
		ValidFrom     time.Time `json:"valid_from"`
	} `json:"prices"`
}

// Seed returns the price rows that ship with this release.
func Seed() ([]model.TokenPrice, error) {
	var f seedFile
	if err := json.Unmarshal(seedJSON, &f); err != nil {
		return nil, fmt.Errorf("parse seed prices: %w", err)
	}
	out := make([]model.TokenPrice, 0, len(f.Prices))
	for _, p := range f.Prices {
		if p.Provider == "" || p.Model == "" || p.ValidFrom.IsZero() || p.InputPerMTok < 0 || p.OutputPerMTok < 0 {
			return nil, fmt.Errorf("bad seed price row for %q/%q", p.Provider, p.Model)
		}
		out = append(out, model.TokenPrice{
			Provider: p.Provider, Model: p.Model,
			InputPerMTok: p.InputPerMTok, OutputPerMTok: p.OutputPerMTok, CachedPerMTok: p.CachedPerMTok,
			ValidFrom: p.ValidFrom.UTC(), Source: "seed",
		})
	}
	return out, nil
}

// Book is an in-memory copy of the price tables. It is safe for concurrent
// use; Replace swaps in a fresh copy after prices change.
type Book struct {
	mu     sync.RWMutex
	tokens map[string][]model.TokenPrice // key provider/model, sorted by ValidFrom
	byMdl  map[string][]model.TokenPrice // key model, for events with unknown provider
	rates  []model.GPURate
}

// New returns a Book holding the given rows.
func New(tokens []model.TokenPrice, rates []model.GPURate) *Book {
	b := &Book{}
	b.Replace(tokens, rates)
	return b
}

// Replace swaps the book's contents.
func (b *Book) Replace(tokens []model.TokenPrice, rates []model.GPURate) {
	byKey := map[string][]model.TokenPrice{}
	byMdl := map[string][]model.TokenPrice{}
	for _, p := range tokens {
		byKey[p.Provider+"/"+p.Model] = append(byKey[p.Provider+"/"+p.Model], p)
		byMdl[p.Model] = append(byMdl[p.Model], p)
	}
	byTime := func(a, b model.TokenPrice) int { return a.ValidFrom.Compare(b.ValidFrom) }
	for _, v := range byKey {
		slices.SortStableFunc(v, byTime)
	}
	for _, v := range byMdl {
		slices.SortStableFunc(v, byTime)
	}
	rs := slices.Clone(rates)
	slices.SortStableFunc(rs, func(a, b model.GPURate) int { return a.ValidFrom.Compare(b.ValidFrom) })

	b.mu.Lock()
	b.tokens, b.byMdl, b.rates = byKey, byMdl, rs
	b.mu.Unlock()
}

// TokenPrice returns the price for provider/model valid at t. When provider
// is "unknown", it matches on the model name alone, but only if exactly one
// provider sells a model by that name.
func (b *Book) TokenPrice(provider, mdl string, t time.Time) (model.TokenPrice, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	rows := b.tokens[provider+"/"+mdl]
	if provider == model.Unknown {
		rows = b.byMdl[mdl]
		for _, r := range rows {
			if r.Provider != rows[0].Provider {
				return model.TokenPrice{}, false
			}
		}
	}
	return latest(rows, t, func(p model.TokenPrice) time.Time { return p.ValidFrom })
}

// GPURate returns the hourly rate for a GPU valid at t. A rate for the GPU's
// UUID beats one for its node, which beats the "*" default.
func (b *Book) GPURate(gpuUUID, node string, t time.Time) (model.GPURate, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, match := range []string{gpuUUID, node, "*"} {
		if match == "" {
			continue
		}
		var rows []model.GPURate
		for _, r := range b.rates {
			if r.MatchGPU == match {
				rows = append(rows, r)
			}
		}
		if r, ok := latest(rows, t, func(r model.GPURate) time.Time { return r.ValidFrom }); ok {
			return r, true
		}
	}
	return model.GPURate{}, false
}

// latest returns the last row (sorted by valid-from) that starts at or before t.
func latest[T any](rows []T, t time.Time, from func(T) time.Time) (T, bool) {
	i, _ := slices.BinarySearchFunc(rows, t, func(r T, t time.Time) int {
		if c := cmp.Compare(from(r).UnixNano(), t.UnixNano()); c != 0 {
			return c
		}
		return -1 // equal valid_from counts as "before", so it is included
	})
	if i == 0 {
		var zero T
		return zero, false
	}
	return rows[i-1], true
}
