// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aixart12/tokenhaus/internal/ingest"
	"github.com/aixart12/tokenhaus/internal/model"
	"github.com/aixart12/tokenhaus/internal/pricebook"
	"github.com/aixart12/tokenhaus/internal/query"
)

type fakeStore struct {
	usage  []model.UsageEvent
	prices []model.TokenPrice
	filter query.Filter
}

func (f *fakeStore) Ping(context.Context) error { return nil }
func (f *fakeStore) Costs(_ context.Context, q query.Filter) ([]query.Row, error) {
	f.filter = q
	return []query.Row{{Customer: "acme", APICost: 5, GPUCost: 7, TotalCost: 12, Requests: 1}}, nil
}
func (f *fakeStore) TokenPrices(context.Context) ([]model.TokenPrice, error) { return f.prices, nil }
func (f *fakeStore) AddTokenPrice(_ context.Context, p model.TokenPrice) (int64, error) {
	p.ID = int64(len(f.prices) + 1)
	f.prices = append(f.prices, p)
	return p.ID, nil
}
func (f *fakeStore) GPURates(context.Context) ([]model.GPURate, error)        { return nil, nil }
func (f *fakeStore) AddGPURate(context.Context, model.GPURate) (int64, error) { return 1, nil }
func (f *fakeStore) WriteUsage(_ context.Context, b []model.UsageEvent) error {
	f.usage = append(f.usage, b...)
	return nil
}
func (f *fakeStore) WriteGPUSamples(context.Context, []model.GPUSample) error { return nil }

func newServer(key string) (*Server, *fakeStore) {
	st := &fakeStore{}
	book := pricebook.New(nil, nil)
	return &Server{Store: st, Ingest: &ingest.Service{Prices: book, Store: st}, Prices: book, APIKey: key}, st
}

func do(t *testing.T, h http.Handler, method, path, ctype, body string, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAuth(t *testing.T) {
	s, _ := newServer("k3y")
	h := s.Handler()
	if rec := do(t, h, "GET", "/healthz", "", ""); rec.Code != http.StatusOK {
		t.Errorf("healthz without key = %d, want 200", rec.Code)
	}
	if rec := do(t, h, "GET", "/api/v1/prices", "", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("no key = %d, want 401", rec.Code)
	}
	if rec := do(t, h, "GET", "/api/v1/prices", "", "", "Authorization", "Bearer nope"); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong key = %d, want 401", rec.Code)
	}
	if rec := do(t, h, "GET", "/api/v1/prices", "", "", "Authorization", "Bearer k3y"); rec.Code != http.StatusOK {
		t.Errorf("right key = %d, want 200", rec.Code)
	}
}

func TestUsageEndpoint(t *testing.T) {
	s, st := newServer("")
	h := s.Handler()
	ts := time.Now().UTC().Format(time.RFC3339)
	good := `{"events":[{"event_id":"a","time":"` + ts + `","provider":"openai","model":"gpt-4o","customer_id":"acme","input_tokens":10}]}`
	if rec := do(t, h, "POST", "/api/v1/usage", "application/json", good); rec.Code != http.StatusAccepted {
		t.Fatalf("good batch = %d %s", rec.Code, rec.Body)
	}
	if len(st.usage) != 1 || st.usage[0].CustomerID != "acme" {
		t.Fatalf("stored %+v", st.usage)
	}
	bad := `{"events":[{"event_id":"b","time":"` + ts + `","model":"m","input_tokens":-1}]}`
	if rec := do(t, h, "POST", "/api/v1/usage", "application/json", bad); rec.Code != http.StatusBadRequest {
		t.Errorf("negative tokens = %d, want 400", rec.Code)
	}
	if rec := do(t, h, "POST", "/api/v1/usage", "application/json", "{"); rec.Code != http.StatusBadRequest {
		t.Errorf("bad json = %d, want 400", rec.Code)
	}
}

func TestOTLPEndpoint(t *testing.T) {
	s, st := newServer("")
	h := s.Handler()
	end := time.Now().UnixNano()
	body := `{"resourceSpans":[{"scopeSpans":[{"spans":[
		{"traceId":"t","spanId":"1","endTimeUnixNano":"` + itoa(end) + `","attributes":[
			{"key":"gen_ai.request.model","value":{"stringValue":"gpt-4o"}},
			{"key":"gen_ai.usage.input_tokens","value":{"intValue":"3"}}]},
		{"traceId":"t","spanId":"2","attributes":[
			{"key":"gen_ai.usage.input_tokens","value":{"intValue":"3"}}]}]}]}]}`

	if rec := do(t, h, "POST", "/v1/traces", "application/x-protobuf", body); rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("protobuf = %d, want 415", rec.Code)
	}

	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write([]byte(body))
	_ = zw.Close()
	rec := do(t, h, "POST", "/v1/traces", "application/json", gz.String(), "Content-Encoding", "gzip")
	if rec.Code != http.StatusOK {
		t.Fatalf("otlp = %d %s", rec.Code, rec.Body)
	}
	var resp struct {
		PartialSuccess struct {
			RejectedSpans string `json:"rejectedSpans"`
		} `json:"partialSuccess"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	// Span 2 has no model or time, so it is rejected; span 1 is stored.
	if resp.PartialSuccess.RejectedSpans != "1" || len(st.usage) != 1 {
		t.Errorf("rejected %q stored %d, want 1 and 1", resp.PartialSuccess.RejectedSpans, len(st.usage))
	}
}

func TestCostsEndpoint(t *testing.T) {
	s, st := newServer("")
	h := s.Handler()
	rec := do(t, h, "GET", "/api/v1/costs?from=2026-12-01T00:00:00Z&to=2026-12-02T00:00:00Z&group_by=customer", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("costs = %d %s", rec.Code, rec.Body)
	}
	if len(st.filter.GroupBy) != 1 || st.filter.GroupBy[0] != "customer" {
		t.Errorf("filter %+v", st.filter)
	}
	var resp struct {
		Total query.Row `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Total.TotalCost != 12 {
		t.Errorf("total %d, want 12", resp.Total.TotalCost)
	}
	if rec := do(t, h, "GET", "/api/v1/costs?from=x&to=y", "", ""); rec.Code != http.StatusBadRequest {
		t.Errorf("bad range = %d, want 400", rec.Code)
	}
}

func TestAddPriceReloadsBook(t *testing.T) {
	s, _ := newServer("")
	h := s.Handler()
	rec := do(t, h, "POST", "/api/v1/prices", "application/json",
		`{"provider":"OpenAI","model":"GPT-X","input_per_mtok":1,"output_per_mtok":2,"valid_from":"2026-01-01T00:00:00Z"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("add price = %d %s", rec.Code, rec.Body)
	}
	if _, ok := s.Prices.TokenPrice("openai", "gpt-x", time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)); !ok {
		t.Error("price book not reloaded after adding a price")
	}
	if rec := do(t, h, "POST", "/api/v1/prices", "application/json", `{"provider":"a","model":"b","input_per_mtok":-1,"valid_from":"2026-01-01T00:00:00Z"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("negative price = %d, want 400", rec.Code)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
