// SPDX-License-Identifier: AGPL-3.0-only

package normalize

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aixart12/tokenhaus/internal/model"
)

var now = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

func valid() Raw {
	return Raw{EventID: "e1", Time: now, Provider: " OpenAI ", Model: "GPT-4o", InputTokens: 10, OutputTokens: 5}
}

func TestUsage(t *testing.T) {
	tests := []struct {
		name    string
		edit    func(*Raw)
		check   func(*testing.T, model.UsageEvent)
		wantErr bool
	}{
		{name: "canonical names and unknown tags", check: func(t *testing.T, e model.UsageEvent) {
			if e.Provider != "openai" || e.Model != "gpt-4o" {
				t.Errorf("provider/model = %q/%q", e.Provider, e.Model)
			}
			if e.CustomerID != model.Unknown || e.Feature != model.Unknown {
				t.Errorf("tags = %q/%q, want unknown", e.CustomerID, e.Feature)
			}
		}},
		{name: "deployment implies self-hosted", edit: func(r *Raw) { r.Provider = ""; r.Deployment = "llama-a" },
			check: func(t *testing.T, e model.UsageEvent) {
				if e.Provider != "self-hosted" || !e.SelfHosted() {
					t.Errorf("provider = %q, selfHosted = %v", e.Provider, e.SelfHosted())
				}
			}},
		{name: "missing event id", edit: func(r *Raw) { r.EventID = " " }, wantErr: true},
		{name: "missing time", edit: func(r *Raw) { r.Time = time.Time{} }, wantErr: true},
		{name: "future time", edit: func(r *Raw) { r.Time = now.Add(time.Hour) }, wantErr: true},
		{name: "missing model", edit: func(r *Raw) { r.Model = "" }, wantErr: true},
		{name: "negative tokens", edit: func(r *Raw) { r.OutputTokens = -1 }, wantErr: true},
		{name: "cached above input", edit: func(r *Raw) { r.CachedTokens = 11 }, wantErr: true},
		{name: "tag too long", edit: func(r *Raw) { r.CustomerID = strings.Repeat("x", MaxTagLen+1) }, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := valid()
			if tc.edit != nil {
				tc.edit(&r)
			}
			e, err := Usage(r, now)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if err != nil && !errors.Is(err, ErrInvalid) {
				t.Errorf("err %v does not wrap ErrInvalid", err)
			}
			if tc.check != nil && err == nil {
				tc.check(t, e)
			}
		})
	}
}

func TestGPUSample(t *testing.T) {
	ok := model.GPUSample{Time: now, GPUUUID: "GPU-1", Busy: 0.5}
	tests := []struct {
		name    string
		edit    func(*model.GPUSample)
		wantErr bool
	}{
		{name: "valid"},
		{name: "busy above one", edit: func(s *model.GPUSample) { s.Busy = 1.1 }, wantErr: true},
		{name: "missing uuid", edit: func(s *model.GPUSample) { s.GPUUUID = "" }, wantErr: true},
		{name: "missing time", edit: func(s *model.GPUSample) { s.Time = time.Time{} }, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := ok
			if tc.edit != nil {
				tc.edit(&s)
			}
			if _, err := GPUSample(s, now); (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}
