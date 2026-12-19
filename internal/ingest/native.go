// SPDX-License-Identifier: AGPL-3.0-only

package ingest

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/aixart12/tokenhaus/internal/model"
	"github.com/aixart12/tokenhaus/internal/normalize"
)

// NativeUsage is one event in a POST /api/v1/usage body.
type NativeUsage struct {
	EventID      string    `json:"event_id"`
	Time         time.Time `json:"time"`
	Provider     string    `json:"provider"`
	Model        string    `json:"model"`
	Deployment   string    `json:"deployment,omitempty"`
	CustomerID   string    `json:"customer_id"`
	Feature      string    `json:"feature"`
	InputTokens  int64     `json:"input_tokens"`
	OutputTokens int64     `json:"output_tokens"`
	CachedTokens int64     `json:"cached_tokens,omitempty"`
	DurationMs   int64     `json:"duration_ms,omitempty"`
}

// NativeGPUSample is one sample in a POST /api/v1/gpu-samples body.
type NativeGPUSample struct {
	Time       time.Time `json:"time"`
	Node       string    `json:"node"`
	GPUUUID    string    `json:"gpu_uuid"`
	Deployment string    `json:"deployment"`
	Busy       float64   `json:"busy"`
}

// DecodeNativeUsage reads {"events": [...]}. Unknown fields are ignored, so a
// client that sends extra data (even prompt text) has it dropped here.
func DecodeNativeUsage(r io.Reader) ([]normalize.Raw, error) {
	var body struct {
		Events []NativeUsage `json:"events"`
	}
	if err := json.NewDecoder(r).Decode(&body); err != nil {
		return nil, fmt.Errorf("%w: decode body: %w", normalize.ErrInvalid, err)
	}
	out := make([]normalize.Raw, len(body.Events))
	for i, e := range body.Events {
		out[i] = normalize.Raw(e)
	}
	return out, nil
}

// DecodeNativeGPUSamples reads {"samples": [...]}.
func DecodeNativeGPUSamples(r io.Reader) ([]model.GPUSample, error) {
	var body struct {
		Samples []NativeGPUSample `json:"samples"`
	}
	if err := json.NewDecoder(r).Decode(&body); err != nil {
		return nil, fmt.Errorf("%w: decode body: %w", normalize.ErrInvalid, err)
	}
	out := make([]model.GPUSample, len(body.Samples))
	for i, s := range body.Samples {
		out[i] = model.GPUSample(s)
	}
	return out, nil
}
