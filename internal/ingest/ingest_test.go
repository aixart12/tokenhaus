// SPDX-License-Identifier: AGPL-3.0-only

package ingest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aixart12/tokenhaus/internal/model"
	"github.com/aixart12/tokenhaus/internal/normalize"
	"github.com/aixart12/tokenhaus/internal/pricebook"
)

var now = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

const otlpBody = `{"resourceSpans":[{
  "resource":{"attributes":[{"key":"tokenhaus.feature","value":{"stringValue":"search"}}]},
  "scopeSpans":[{"spans":[
    {"traceId":"t1","spanId":"s1","startTimeUnixNano":"1797681590000000000","endTimeUnixNano":"1797681600000000000",
     "attributes":[
       {"key":"gen_ai.provider.name","value":{"stringValue":"openai"}},
       {"key":"gen_ai.request.model","value":{"stringValue":"gpt-4o-2024"}},
       {"key":"gen_ai.response.model","value":{"stringValue":"gpt-4o"}},
       {"key":"gen_ai.usage.input_tokens","value":{"intValue":"1000"}},
       {"key":"gen_ai.usage.output_tokens","value":{"intValue":200}},
       {"key":"gen_ai.usage.cache_read.input_tokens","value":{"intValue":"400"}},
       {"key":"gen_ai.input.messages","value":{"stringValue":"SECRET PROMPT"}},
       {"key":"tokenhaus.customer_id","value":{"stringValue":"acme"}}]},
    {"traceId":"t1","spanId":"s2","endTimeUnixNano":"1797681600000000000",
     "attributes":[
       {"key":"gen_ai.system","value":{"stringValue":"anthropic"}},
       {"key":"gen_ai.request.model","value":{"stringValue":"claude"}},
       {"key":"gen_ai.usage.prompt_tokens","value":{"intValue":"5"}},
       {"key":"tokenhaus.feature","value":{"stringValue":"chat"}}]},
    {"traceId":"t1","spanId":"s3","attributes":[{"key":"http.method","value":{"stringValue":"GET"}}]}
  ]}]}]}`

func TestDecodeOTLPTraces(t *testing.T) {
	res, err := DecodeOTLPTraces(strings.NewReader(otlpBody))
	if err != nil {
		t.Fatal(err)
	}
	if res.Skipped != 1 || len(res.Events) != 2 {
		t.Fatalf("events %d skipped %d, want 2 and 1", len(res.Events), res.Skipped)
	}
	got := res.Events[0]
	want := normalize.Raw{
		EventID: "t1:s1", Time: time.Unix(0, 1797681600000000000), Provider: "openai", Model: "gpt-4o",
		CustomerID: "acme", Feature: "search", InputTokens: 1000, OutputTokens: 200, CachedTokens: 400, DurationMs: 10_000,
	}
	if got != want {
		t.Errorf("span 1:\n got %+v\nwant %+v", got, want)
	}
	second := res.Events[1]
	if second.Provider != "anthropic" || second.InputTokens != 5 || second.Feature != "chat" {
		t.Errorf("span 2 fallbacks/overrides wrong: %+v", second)
	}
	for _, e := range res.Events {
		if strings.Contains(e.CustomerID+e.Feature+e.Model+e.Provider+e.Deployment+e.EventID, "SECRET") {
			t.Fatal("prompt text leaked into an event")
		}
	}
}

func TestDecodeOTLPTracesBadJSON(t *testing.T) {
	if _, err := DecodeOTLPTraces(strings.NewReader("{")); !errors.Is(err, normalize.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

type memWriter struct {
	usage []model.UsageEvent
	gpu   []model.GPUSample
}

func (m *memWriter) WriteUsage(_ context.Context, b []model.UsageEvent) error {
	m.usage = append(m.usage, b...)
	return nil
}

func (m *memWriter) WriteGPUSamples(_ context.Context, b []model.GPUSample) error {
	m.gpu = append(m.gpu, b...)
	return nil
}

func TestServiceUsagePricing(t *testing.T) {
	cachedPrice := int64(1_250_000)
	book := pricebook.New([]model.TokenPrice{{
		ID: 7, Provider: "openai", Model: "gpt-4o", InputPerMTok: 2_500_000, OutputPerMTok: 10_000_000,
		CachedPerMTok: &cachedPrice, ValidFrom: now.Add(-24 * time.Hour),
	}}, nil)
	w := &memWriter{}
	svc := &Service{Prices: book, Store: w, Now: func() time.Time { return now }}

	err := svc.Usage(context.Background(), []normalize.Raw{
		{EventID: "a", Time: now, Provider: "openai", Model: "gpt-4o", InputTokens: 1000, CachedTokens: 400, OutputTokens: 200},
		{EventID: "b", Time: now, Provider: "openai", Model: "no-price", InputTokens: 1},
		{EventID: "c", Time: now, Model: "llama", Deployment: "llama-a", InputTokens: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(w.usage) != 3 {
		t.Fatalf("wrote %d events, want 3", len(w.usage))
	}
	// 600 x 2.5 + 400 x 1.25 + 200 x 10 = 1500 + 500 + 2000 micro-USD
	if a := w.usage[0]; a.APICost == nil || *a.APICost != 4000 || a.PriceID == nil || *a.PriceID != 7 {
		t.Errorf("priced event: cost %v price %v, want 4000 and 7", a.APICost, a.PriceID)
	}
	if w.usage[1].APICost != nil {
		t.Error("unpriced model got a cost; it must stay unknown")
	}
	if w.usage[2].APICost != nil {
		t.Error("self-hosted event got a token cost")
	}
}

func TestServiceUsageRejectsWholeBatch(t *testing.T) {
	w := &memWriter{}
	svc := &Service{Store: w, Now: func() time.Time { return now }}
	err := svc.Usage(context.Background(), []normalize.Raw{
		{EventID: "ok", Time: now, Model: "m"},
		{EventID: "", Time: now, Model: "m"},
	})
	if !errors.Is(err, normalize.ErrInvalid) || !strings.Contains(err.Error(), "event 1") {
		t.Fatalf("err = %v, want ErrInvalid naming event 1", err)
	}
	if len(w.usage) != 0 {
		t.Error("partial batch was written")
	}
}

func TestDecodeNative(t *testing.T) {
	raws, err := DecodeNativeUsage(strings.NewReader(`{"events":[{"event_id":"x","time":"2026-12-19T12:00:00Z","model":"m","customer_id":"c","prompt":"dropped"}]}`))
	if err != nil || len(raws) != 1 || raws[0].CustomerID != "c" {
		t.Fatalf("raws %+v err %v", raws, err)
	}
	samples, err := DecodeNativeGPUSamples(strings.NewReader(`{"samples":[{"time":"2026-12-19T12:00:00Z","gpu_uuid":"GPU-1","busy":0.25}]}`))
	if err != nil || len(samples) != 1 || samples[0].Busy != 0.25 {
		t.Fatalf("samples %+v err %v", samples, err)
	}
}
