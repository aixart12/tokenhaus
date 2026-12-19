// SPDX-License-Identifier: AGPL-3.0-only

// Package e2e drives the whole slice against a real Postgres with
// TimescaleDB: HTTP ingest, pricing, GPU attribution and the cost query.
// It runs only when TOKENHAUS_TEST_DATABASE_URL is set, and it drops and
// recreates the schema in that database.
package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/aixart12/tokenhaus/internal/api"
	"github.com/aixart12/tokenhaus/internal/attribution"
	"github.com/aixart12/tokenhaus/internal/ingest"
	"github.com/aixart12/tokenhaus/internal/model"
	"github.com/aixart12/tokenhaus/internal/pricebook"
	"github.com/aixart12/tokenhaus/internal/query"
	"github.com/aixart12/tokenhaus/internal/store/postgres"
)

func resetSchema(ctx context.Context, t *testing.T, url string) {
	t.Helper()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public"); err != nil {
		t.Fatal(err)
	}
}

func TestSlice(t *testing.T) {
	url := os.Getenv("TOKENHAUS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TOKENHAUS_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	resetSchema(ctx, t, url)

	st, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil { // second run is a no-op
		t.Fatalf("re-migrate: %v", err)
	}
	seed, err := pricebook.Seed()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SeedTokenPrices(ctx, seed); err != nil {
		t.Fatal(err)
	}
	if err := st.SeedTokenPrices(ctx, seed); err != nil { // seeding twice adds nothing
		t.Fatal(err)
	}
	book := pricebook.New(nil, nil)
	if err := api.ReloadPrices(ctx, st, book); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer((&api.Server{
		Store: st, Ingest: &ingest.Service{Prices: book, Store: st}, Prices: book, APIKey: "secret",
	}).Handler())
	defer srv.Close()

	post := func(path, body string) {
		t.Helper()
		req, _ := http.NewRequest("POST", srv.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode >= 300 {
			var e map[string]string
			_ = json.NewDecoder(resp.Body).Decode(&e)
			t.Fatalf("POST %s = %d %v", path, resp.StatusCode, e)
		}
	}

	// Use a fixed minute well in the past so windows are closed.
	w0 := time.Now().UTC().Truncate(time.Hour).Add(-2 * time.Hour)
	at := func(sec int) string { return w0.Add(time.Duration(sec) * time.Second).Format(time.RFC3339) }

	// A GPU at $6/hour = 100,000 micro-USD per minute, half busy.
	post("/api/v1/gpu-rates", `{"match_gpu":"*","per_hour_musd":6000000,"valid_from":"2020-01-01T00:00:00Z"}`)
	post("/api/v1/gpu-samples", fmt.Sprintf(`{"samples":[
		{"time":%q,"gpu_uuid":"GPU-1","node":"n1","deployment":"llama","busy":0.4},
		{"time":%q,"gpu_uuid":"GPU-1","node":"n1","deployment":"llama","busy":0.6}]}`, at(10), at(40)))

	// API usage through OTLP: gpt-4o at $2.50/$10 per MTok, 400 of 1000 input
	// tokens cached at $1.25. Cost = 600*2.5 + 400*1.25 + 200*10 = 4,000.
	end := w0.Add(20 * time.Second).UnixNano()
	post("/v1/traces", fmt.Sprintf(`{"resourceSpans":[{"resource":{"attributes":[
		{"key":"tokenhaus.feature","value":{"stringValue":"search"}}]},
		"scopeSpans":[{"spans":[{"traceId":"t1","spanId":"s1","endTimeUnixNano":"%d","attributes":[
			{"key":"gen_ai.provider.name","value":{"stringValue":"openai"}},
			{"key":"gen_ai.response.model","value":{"stringValue":"gpt-4o"}},
			{"key":"gen_ai.usage.input_tokens","value":{"intValue":"1000"}},
			{"key":"gen_ai.usage.cache_read.input_tokens","value":{"intValue":"400"}},
			{"key":"gen_ai.usage.output_tokens","value":{"intValue":"200"}},
			{"key":"tokenhaus.customer_id","value":{"stringValue":"acme"}}]}]}]}]}`, end))

	// Self-hosted usage plus one request for a model with no price. The
	// duplicate event_id "h1" must be stored once.
	usage := fmt.Sprintf(`{"events":[
		{"event_id":"h1","time":%[1]q,"model":"llama-3","deployment":"llama","customer_id":"acme","feature":"chat","input_tokens":100,"output_tokens":200},
		{"event_id":"h2","time":%[1]q,"model":"llama-3","deployment":"llama","customer_id":"beta","feature":"chat","input_tokens":50,"output_tokens":50},
		{"event_id":"u1","time":%[1]q,"provider":"mystery","model":"no-price","customer_id":"beta","feature":"chat","input_tokens":5}]}`, at(30))
	post("/api/v1/usage", usage)
	post("/api/v1/usage", usage)

	job := &attribution.Job{Store: st, Rate: func(g, n string, t time.Time) (int64, bool) {
		r, ok := book.GPURate(g, n, t)
		return r.PerHourMUSD, ok
	}}
	n, err := job.Run(ctx, w0.Add(10*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if n != 7 { // windows 12:00..12:06 are closed at 12:10 with 3m lateness
		t.Errorf("attributed %d windows, want 7", n)
	}
	if n, _ := job.Run(ctx, w0.Add(10*time.Minute)); n != 0 {
		t.Errorf("rerun attributed %d windows, want 0", n)
	}

	getCosts := func(groupBy string) map[string]query.Row {
		t.Helper()
		u := fmt.Sprintf("%s/api/v1/costs?from=%s&to=%s&group_by=%s", srv.URL,
			w0.Format(time.RFC3339), w0.Add(time.Hour).Format(time.RFC3339), groupBy)
		req, _ := http.NewRequest("GET", u, nil)
		req.Header.Set("Authorization", "Bearer secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var body struct {
			Rows  []query.Row `json:"rows"`
			Total query.Row   `json:"total"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		out := map[string]query.Row{"__total__": body.Total}
		for _, r := range body.Rows {
			out[r.Customer+"|"+r.Feature] = r
		}
		return out
	}

	got := getCosts("customer,feature")
	// GPU minute: busy 0.5, so idle 50,000; busy 50,000 split by tokens
	// 300 (acme) : 100 (beta) = 37,500 : 12,500.
	checks := []struct {
		key           string
		api, gpu      int64
		reqs, unknown int64
	}{
		{key: "acme|search", api: 4_000, reqs: 1},
		{key: "acme|chat", gpu: 37_500, reqs: 1},
		{key: "beta|chat", gpu: 12_500, reqs: 2, unknown: 1},
		{key: model.Idle + "|" + model.Idle, gpu: 50_000},
		{key: "__total__", api: 4_000, gpu: 100_000, reqs: 4, unknown: 1},
	}
	for _, c := range checks {
		r, ok := got[c.key]
		if !ok {
			t.Errorf("missing row %s in %v", c.key, got)
			continue
		}
		if r.APICost != c.api || r.GPUCost != c.gpu || r.Requests != c.reqs || r.UnknownCostRequests != c.unknown {
			t.Errorf("%s: api %d gpu %d reqs %d unknown %d, want %d %d %d %d",
				c.key, r.APICost, r.GPUCost, r.Requests, r.UnknownCostRequests, c.api, c.gpu, c.reqs, c.unknown)
		}
	}
}
