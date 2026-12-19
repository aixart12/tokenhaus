// SPDX-License-Identifier: AGPL-3.0-only

package ingest

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/aixart12/tokenhaus/internal/normalize"
)

// OpenTelemetry gen_ai attribute names. The conventions are still in
// development, so older names are accepted as fallbacks.
//
//nolint:gosec // G101 misreads "tokens" in attribute names as credentials
const (
	attrProvider       = "gen_ai.provider.name"
	attrSystem         = "gen_ai.system" // older name for the provider
	attrResponseModel  = "gen_ai.response.model"
	attrRequestModel   = "gen_ai.request.model"
	attrInputTokens    = "gen_ai.usage.input_tokens"
	attrPromptTokens   = "gen_ai.usage.prompt_tokens" // older name
	attrOutputTokens   = "gen_ai.usage.output_tokens"
	attrComplTokens    = "gen_ai.usage.completion_tokens" // older name
	attrCacheReadInput = "gen_ai.usage.cache_read.input_tokens"

	attrCustomer   = "tokenhaus.customer_id"
	attrFeature    = "tokenhaus.feature"
	attrDeployment = "tokenhaus.deployment"
)

// OTLP/JSON shapes, cut down to the fields we read. Everything else in the
// request, including prompt and completion attributes, is never decoded.
type otlpTraces struct {
	ResourceSpans []struct {
		Resource struct {
			Attributes []otlpKV `json:"attributes"`
		} `json:"resource"`
		ScopeSpans []struct {
			Spans []otlpSpan `json:"spans"`
		} `json:"scopeSpans"`
	} `json:"resourceSpans"`
}

type otlpSpan struct {
	TraceID           string   `json:"traceId"`
	SpanID            string   `json:"spanId"`
	StartTimeUnixNano flexInt  `json:"startTimeUnixNano"`
	EndTimeUnixNano   flexInt  `json:"endTimeUnixNano"`
	Attributes        []otlpKV `json:"attributes"`
}

type otlpKV struct {
	Key   string `json:"key"`
	Value struct {
		StringValue *string  `json:"stringValue"`
		IntValue    *flexInt `json:"intValue"`
		DoubleValue *float64 `json:"doubleValue"`
	} `json:"value"`
}

// flexInt accepts an int64 sent as a JSON number or as a string, since
// OTLP/JSON encodes 64-bit integers as strings.
type flexInt int64

func (f *flexInt) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		b = []byte(s)
	}
	v, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil {
		return fmt.Errorf("not an integer: %w", err)
	}
	*f = flexInt(v)
	return nil
}

type attrs map[string]otlpKV

func (a attrs) str(keys ...string) string {
	for _, k := range keys {
		if kv, ok := a[k]; ok && kv.Value.StringValue != nil {
			return *kv.Value.StringValue
		}
	}
	return ""
}

func (a attrs) num(keys ...string) (int64, bool) {
	for _, k := range keys {
		kv, ok := a[k]
		if !ok {
			continue
		}
		switch {
		case kv.Value.IntValue != nil:
			return int64(*kv.Value.IntValue), true
		case kv.Value.DoubleValue != nil:
			return int64(*kv.Value.DoubleValue), true
		case kv.Value.StringValue != nil:
			if v, err := strconv.ParseInt(*kv.Value.StringValue, 10, 64); err == nil {
				return v, true
			}
		}
	}
	return 0, false
}

// OTLPResult says how many spans became usage events.
type OTLPResult struct {
	Events  []normalize.Raw
	Skipped int // spans with no gen_ai token counts, such as plain HTTP spans
}

// DecodeOTLPTraces reads an OTLP/HTTP JSON trace export and returns one Raw
// per span that carries gen_ai token counts. Span attributes win over
// resource attributes, so a service can set tokenhaus.feature once on its
// resource and override it per span.
func DecodeOTLPTraces(r io.Reader) (OTLPResult, error) {
	var req otlpTraces
	if err := json.NewDecoder(r).Decode(&req); err != nil {
		return OTLPResult{}, fmt.Errorf("%w: decode otlp traces: %w", normalize.ErrInvalid, err)
	}
	var res OTLPResult
	for _, rs := range req.ResourceSpans {
		for _, ss := range rs.ScopeSpans {
			for _, sp := range ss.Spans {
				a := attrs{}
				for _, kv := range rs.Resource.Attributes {
					a[kv.Key] = kv
				}
				for _, kv := range sp.Attributes {
					a[kv.Key] = kv
				}
				in, okIn := a.num(attrInputTokens, attrPromptTokens)
				out, okOut := a.num(attrOutputTokens, attrComplTokens)
				if !okIn && !okOut {
					res.Skipped++
					continue
				}
				cached, _ := a.num(attrCacheReadInput)
				end := int64(sp.EndTimeUnixNano)
				var dur int64
				if sp.StartTimeUnixNano > 0 && end > int64(sp.StartTimeUnixNano) {
					dur = (end - int64(sp.StartTimeUnixNano)) / int64(time.Millisecond)
				}
				var ts time.Time
				if end > 0 {
					ts = time.Unix(0, end)
				}
				res.Events = append(res.Events, normalize.Raw{
					EventID:      sp.TraceID + ":" + sp.SpanID,
					Time:         ts,
					Provider:     a.str(attrProvider, attrSystem),
					Model:        a.str(attrResponseModel, attrRequestModel),
					Deployment:   a.str(attrDeployment),
					CustomerID:   a.str(attrCustomer),
					Feature:      a.str(attrFeature),
					InputTokens:  in,
					OutputTokens: out,
					CachedTokens: cached,
					DurationMs:   dur,
				})
			}
		}
	}
	return res, nil
}
