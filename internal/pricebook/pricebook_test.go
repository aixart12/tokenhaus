// SPDX-License-Identifier: AGPL-3.0-only

package pricebook

import (
	"testing"
	"time"

	"github.com/aixart12/tokenhaus/internal/model"
)

func day(d int) time.Time { return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC) }

func TestTokenPrice(t *testing.T) {
	b := New([]model.TokenPrice{
		{ID: 1, Provider: "openai", Model: "m", InputPerMTok: 10, ValidFrom: day(1)},
		{ID: 2, Provider: "openai", Model: "m", InputPerMTok: 20, ValidFrom: day(10)},
		{ID: 3, Provider: "a", Model: "shared", ValidFrom: day(1)},
		{ID: 4, Provider: "b", Model: "shared", ValidFrom: day(1)},
	}, nil)
	tests := []struct {
		name     string
		provider string
		model    string
		at       time.Time
		wantID   int64
		wantOK   bool
	}{
		{name: "before any price", provider: "openai", model: "m", at: day(1).Add(-time.Second)},
		{name: "exactly at valid_from", provider: "openai", model: "m", at: day(1), wantID: 1, wantOK: true},
		{name: "old price before change", provider: "openai", model: "m", at: day(9), wantID: 1, wantOK: true},
		{name: "new price after change", provider: "openai", model: "m", at: day(20), wantID: 2, wantOK: true},
		{name: "unknown provider, unique model", provider: model.Unknown, model: "m", at: day(20), wantID: 2, wantOK: true},
		{name: "unknown provider, ambiguous model", provider: model.Unknown, model: "shared", at: day(20)},
		{name: "no such model", provider: "openai", model: "x", at: day(20)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, ok := b.TokenPrice(tc.provider, tc.model, tc.at)
			if ok != tc.wantOK || p.ID != tc.wantID {
				t.Errorf("got id %d ok %v, want id %d ok %v", p.ID, ok, tc.wantID, tc.wantOK)
			}
		})
	}
}

func TestGPURate(t *testing.T) {
	b := New(nil, []model.GPURate{
		{ID: 1, MatchGPU: "*", PerHourMUSD: 1, ValidFrom: day(1)},
		{ID: 2, MatchGPU: "node-a", PerHourMUSD: 2, ValidFrom: day(1)},
		{ID: 3, MatchGPU: "GPU-1", PerHourMUSD: 3, ValidFrom: day(5)},
	})
	tests := []struct {
		name, gpu, node string
		at              time.Time
		wantID          int64
	}{
		{name: "uuid beats node", gpu: "GPU-1", node: "node-a", at: day(6), wantID: 3},
		{name: "uuid rate not valid yet falls back to node", gpu: "GPU-1", node: "node-a", at: day(2), wantID: 2},
		{name: "default", gpu: "GPU-9", node: "node-z", at: day(2), wantID: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, ok := b.GPURate(tc.gpu, tc.node, tc.at)
			if !ok || r.ID != tc.wantID {
				t.Errorf("got id %d ok %v, want id %d", r.ID, ok, tc.wantID)
			}
		})
	}
	if _, ok := New(nil, nil).GPURate("g", "n", day(1)); ok {
		t.Error("empty book returned a rate")
	}
}

func TestSeed(t *testing.T) {
	rows, err := Seed()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		t.Fatal("seed is empty")
	}
}
