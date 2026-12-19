// SPDX-License-Identifier: AGPL-3.0-only

// Package api serves the Tokenhaus HTTP API: ingest, cost queries and price
// management.
package api

import (
	"compress/gzip"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/aixart12/tokenhaus/internal/ingest"
	"github.com/aixart12/tokenhaus/internal/model"
	"github.com/aixart12/tokenhaus/internal/normalize"
	"github.com/aixart12/tokenhaus/internal/pricebook"
	"github.com/aixart12/tokenhaus/internal/query"
)

// maxBody caps request bodies, compressed or not.
const maxBody = 16 << 20

// Store is what the API reads and writes directly.
type Store interface {
	Ping(ctx context.Context) error
	Costs(ctx context.Context, f query.Filter) ([]query.Row, error)
	TokenPrices(ctx context.Context) ([]model.TokenPrice, error)
	AddTokenPrice(ctx context.Context, p model.TokenPrice) (int64, error)
	GPURates(ctx context.Context) ([]model.GPURate, error)
	AddGPURate(ctx context.Context, r model.GPURate) (int64, error)
}

// Server holds the API's dependencies.
type Server struct {
	Store  Store
	Ingest *ingest.Service
	Prices *pricebook.Book
	// APIKey, when set, must be sent as "Authorization: Bearer <key>" on
	// every route except health checks.
	APIKey string
	Logger *slog.Logger
}

// Handler returns the HTTP handler for all routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /readyz", s.ready)

	authed := http.NewServeMux()
	authed.HandleFunc("POST /v1/traces", s.otlpTraces)
	authed.HandleFunc("POST /api/v1/usage", s.usage)
	authed.HandleFunc("POST /api/v1/gpu-samples", s.gpuSamples)
	authed.HandleFunc("GET /api/v1/costs", s.costs)
	authed.HandleFunc("GET /api/v1/prices", s.listPrices)
	authed.HandleFunc("POST /api/v1/prices", s.addPrice)
	authed.HandleFunc("GET /api/v1/gpu-rates", s.listGPURates)
	authed.HandleFunc("POST /api/v1/gpu-rates", s.addGPURate)
	mux.Handle("/", s.auth(authed))
	return mux
}

func (s *Server) log() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

func (s *Server) auth(next http.Handler) http.Handler {
	if s.APIKey == "" {
		return next
	}
	want := []byte("Bearer " + s.APIKey)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("Authorization"))
		if subtle.ConstantTimeCompare(got, want) != 1 {
			writeError(w, http.StatusUnauthorized, "missing or wrong API key")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.Store.Ping(ctx); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database unreachable")
		return
	}
	w.WriteHeader(http.StatusOK)
}

// body returns the request body, capped and gunzipped if needed.
func body(w http.ResponseWriter, r *http.Request) (io.ReadCloser, error) {
	rc := http.MaxBytesReader(w, r.Body, maxBody)
	if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
		zr, err := gzip.NewReader(rc)
		if err != nil {
			return nil, fmt.Errorf("%w: bad gzip body", normalize.ErrInvalid)
		}
		return struct {
			io.Reader
			io.Closer
		}{io.LimitReader(zr, maxBody), rc}, nil
	}
	return rc, nil
}

func isJSON(r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mt == "application/json"
}

func (s *Server) otlpTraces(w http.ResponseWriter, r *http.Request) {
	if !isJSON(r) {
		// Protobuf OTLP is planned; until then, tell exporters clearly.
		writeError(w, http.StatusUnsupportedMediaType, "only OTLP/HTTP JSON is supported; set the exporter protocol to http/json")
		return
	}
	b, err := body(w, r)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer func() { _ = b.Close() }()
	res, err := ingest.DecodeOTLPTraces(b)
	if err != nil {
		s.fail(w, err)
		return
	}
	rejected, err := s.Ingest.UsageLenient(r.Context(), res.Events)
	if err != nil {
		s.fail(w, err)
		return
	}
	// OTLP/HTTP response: an ExportTraceServiceResponse in JSON.
	resp := map[string]any{}
	if rejected > 0 {
		resp["partialSuccess"] = map[string]any{
			"rejectedSpans": fmt.Sprint(rejected),
			"errorMessage":  "some gen_ai spans failed validation",
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) usage(w http.ResponseWriter, r *http.Request) {
	b, err := body(w, r)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer func() { _ = b.Close() }()
	raws, err := ingest.DecodeNativeUsage(b)
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.Ingest.Usage(r.Context(), raws); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]int{"accepted": len(raws)})
}

func (s *Server) gpuSamples(w http.ResponseWriter, r *http.Request) {
	b, err := body(w, r)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer func() { _ = b.Close() }()
	samples, err := ingest.DecodeNativeGPUSamples(b)
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.Ingest.GPUSamples(r.Context(), samples); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]int{"accepted": len(samples)})
}

func (s *Server) costs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, err := query.Parse(q.Get("from"), q.Get("to"), q.Get("group_by"))
	if err != nil {
		s.fail(w, err)
		return
	}
	rows, err := s.Store.Costs(r.Context(), f)
	if err != nil {
		s.fail(w, err)
		return
	}
	var total query.Row
	for _, row := range rows {
		total.APICost += row.APICost
		total.GPUCost += row.GPUCost
		total.TotalCost += row.TotalCost
		total.InputTokens += row.InputTokens
		total.OutputTokens += row.OutputTokens
		total.Requests += row.Requests
		total.UnknownCostRequests += row.UnknownCostRequests
	}
	if rows == nil {
		rows = []query.Row{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"from": f.From, "to": f.To, "group_by": f.GroupBy, "currency": "USD", "unit": "micro-USD",
		"rows": rows, "total": total,
	})
}

type priceJSON struct {
	ID            int64     `json:"id,omitempty"`
	Provider      string    `json:"provider"`
	Model         string    `json:"model"`
	InputPerMTok  int64     `json:"input_per_mtok"`
	OutputPerMTok int64     `json:"output_per_mtok"`
	CachedPerMTok *int64    `json:"cached_per_mtok,omitempty"`
	ValidFrom     time.Time `json:"valid_from"`
	Source        string    `json:"source,omitempty"`
}

func (s *Server) listPrices(w http.ResponseWriter, r *http.Request) {
	ps, err := s.Store.TokenPrices(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]priceJSON, len(ps))
	for i, p := range ps {
		out[i] = priceJSON(p)
	}
	writeJSON(w, http.StatusOK, map[string]any{"prices": out})
}

func (s *Server) addPrice(w http.ResponseWriter, r *http.Request) {
	var p priceJSON
	if err := decodeOne(w, r, &p); err != nil {
		s.fail(w, err)
		return
	}
	p.Provider, p.Model = strings.ToLower(strings.TrimSpace(p.Provider)), strings.ToLower(strings.TrimSpace(p.Model))
	if p.Provider == "" || p.Model == "" || p.ValidFrom.IsZero() || p.InputPerMTok < 0 || p.OutputPerMTok < 0 ||
		(p.CachedPerMTok != nil && *p.CachedPerMTok < 0) {
		writeError(w, http.StatusBadRequest, "provider, model and valid_from are required; prices must not be negative")
		return
	}
	id, err := s.Store.AddTokenPrice(r.Context(), model.TokenPrice{
		Provider: p.Provider, Model: p.Model, InputPerMTok: p.InputPerMTok, OutputPerMTok: p.OutputPerMTok,
		CachedPerMTok: p.CachedPerMTok, ValidFrom: p.ValidFrom.UTC(),
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.reloadPrices(r.Context()); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

type gpuRateJSON struct {
	ID          int64     `json:"id,omitempty"`
	MatchGPU    string    `json:"match_gpu"`
	PerHourMUSD int64     `json:"per_hour_musd"`
	ValidFrom   time.Time `json:"valid_from"`
}

func (s *Server) listGPURates(w http.ResponseWriter, r *http.Request) {
	rs, err := s.Store.GPURates(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]gpuRateJSON, len(rs))
	for i, g := range rs {
		out[i] = gpuRateJSON(g)
	}
	writeJSON(w, http.StatusOK, map[string]any{"gpu_rates": out})
}

func (s *Server) addGPURate(w http.ResponseWriter, r *http.Request) {
	var g gpuRateJSON
	if err := decodeOne(w, r, &g); err != nil {
		s.fail(w, err)
		return
	}
	g.MatchGPU = strings.TrimSpace(g.MatchGPU)
	if g.MatchGPU == "" || g.ValidFrom.IsZero() || g.PerHourMUSD < 0 {
		writeError(w, http.StatusBadRequest, "match_gpu and valid_from are required; per_hour_musd must not be negative")
		return
	}
	id, err := s.Store.AddGPURate(r.Context(), model.GPURate{MatchGPU: g.MatchGPU, PerHourMUSD: g.PerHourMUSD, ValidFrom: g.ValidFrom.UTC()})
	if err != nil {
		s.fail(w, err)
		return
	}
	if err := s.reloadPrices(r.Context()); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

// reloadPrices refreshes the in-memory price book after a change.
func (s *Server) reloadPrices(ctx context.Context) error {
	return ReloadPrices(ctx, s.Store, s.Prices)
}

// ReloadPrices loads every price and GPU rate from st into book.
func ReloadPrices(ctx context.Context, st interface {
	TokenPrices(ctx context.Context) ([]model.TokenPrice, error)
	GPURates(ctx context.Context) ([]model.GPURate, error)
}, book *pricebook.Book) error {
	ps, err := st.TokenPrices(ctx)
	if err != nil {
		return err
	}
	rs, err := st.GPURates(ctx)
	if err != nil {
		return err
	}
	book.Replace(ps, rs)
	return nil
}

func decodeOne(w http.ResponseWriter, r *http.Request, v any) error {
	b, err := body(w, r)
	if err != nil {
		return err
	}
	defer func() { _ = b.Close() }()
	if err := json.NewDecoder(b).Decode(v); err != nil {
		return fmt.Errorf("%w: decode body: %w", normalize.ErrInvalid, err)
	}
	return nil
}

// fail maps an error to a status. Client errors echo the message; server
// errors are logged and hidden.
func (s *Server) fail(w http.ResponseWriter, err error) {
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
	case errors.Is(err, normalize.ErrInvalid), errors.Is(err, query.ErrBadQuery):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		s.log().Error("request failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // the client may have gone; nothing to do
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
