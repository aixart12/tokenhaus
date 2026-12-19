// SPDX-License-Identifier: AGPL-3.0-only

// Package model holds the domain types shared across Tokenhaus.
// It has no I/O and no dependencies outside the standard library.
package model

import "time"

// Tag values used when the source did not say, or for cost that is not tied
// to a request.
const (
	Unknown      = "unknown"
	Idle         = "__idle__"
	Unattributed = "__unattributed__"
)

// UsageEvent is one LLM request after normalisation. It never holds prompt or
// completion text.
type UsageEvent struct {
	EventID      string    // span ID or client-supplied ID, used for dedupe
	Time         time.Time // request end time
	Provider     string    // "openai", "anthropic", "self-hosted", ...
	Model        string    // canonical model name
	Deployment   string    // self-hosted only: which server served it
	CustomerID   string    // "unknown" if missing
	Feature      string    // "unknown" if missing
	InputTokens  int64     // includes CachedTokens
	OutputTokens int64
	CachedTokens int64 // input tokens served from a prompt cache
	DurationMs   int64

	// Set by pricing at ingest. APICost is nil when the request is
	// self-hosted or when no price matched.
	APICost *int64
	PriceID *int64
}

// SelfHosted reports whether the request ran on our own GPUs, so it is costed
// by GPU attribution instead of a token price.
func (e UsageEvent) SelfHosted() bool { return e.Deployment != "" }

// GPUSample is one scrape of one GPU.
type GPUSample struct {
	Time       time.Time
	Node       string
	GPUUUID    string
	Deployment string  // which model deployment the GPU serves
	Busy       float64 // 0..1
}

// Allocation is one slice of a GPU's cost for one 1-minute window.
type Allocation struct {
	WindowStart time.Time
	GPUUUID     string
	CustomerID  string // Idle or Unattributed for cost not tied to a request
	Feature     string
	Model       string
	CostMUSD    int64
	Weight      int64 // weighted tokens used for the split
}

// TokenPrice is one versioned row of the price book. Prices are micro-USD
// per million tokens.
type TokenPrice struct {
	ID            int64
	Provider      string
	Model         string
	InputPerMTok  int64
	OutputPerMTok int64
	CachedPerMTok *int64 // nil means cached tokens cost the input price
	ValidFrom     time.Time
	Source        string // "seed" or "override"
}

// GPURate is a versioned hourly price for one GPU, one node, or all GPUs.
type GPURate struct {
	ID          int64
	MatchGPU    string // GPU UUID, node name, or "*"
	PerHourMUSD int64
	ValidFrom   time.Time
}
