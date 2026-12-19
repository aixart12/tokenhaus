// SPDX-License-Identifier: AGPL-3.0-only

// Package normalize validates incoming usage and turns it into
// model.UsageEvent. Only the fields named in Raw survive, so prompt and
// completion text can never reach storage.
package normalize

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aixart12/tokenhaus/internal/model"
)

// MaxTagLen caps every string field, so one bad client cannot bloat storage.
const MaxTagLen = 256

// SelfHosted is the provider name for requests served by our own GPUs.
const SelfHosted = "self-hosted"

// maxSkew is how far in the future an event may claim to be.
const maxSkew = 10 * time.Minute

// Raw is usage as a client sent it, before validation.
type Raw struct {
	EventID      string
	Time         time.Time
	Provider     string
	Model        string
	Deployment   string
	CustomerID   string
	Feature      string
	InputTokens  int64
	OutputTokens int64
	CachedTokens int64
	DurationMs   int64
}

// ErrInvalid wraps every validation failure.
var ErrInvalid = errors.New("invalid usage event")

// Usage validates r and returns the normalised event. now is used to reject
// events stamped too far in the future.
func Usage(r Raw, now time.Time) (model.UsageEvent, error) {
	e := model.UsageEvent{
		EventID:      strings.TrimSpace(r.EventID),
		Time:         r.Time.UTC(),
		Provider:     canonical(r.Provider),
		Model:        canonical(r.Model),
		Deployment:   strings.TrimSpace(r.Deployment),
		CustomerID:   orUnknown(r.CustomerID),
		Feature:      orUnknown(r.Feature),
		InputTokens:  r.InputTokens,
		OutputTokens: r.OutputTokens,
		CachedTokens: r.CachedTokens,
		DurationMs:   r.DurationMs,
	}
	switch {
	case e.Deployment != "":
		// Self-hosted cost comes from GPU attribution, which reports under
		// this provider, so keep the two sides grouped together.
		e.Provider = SelfHosted
	case e.Provider == "":
		e.Provider = model.Unknown
	}
	switch {
	case e.EventID == "":
		return model.UsageEvent{}, fmt.Errorf("%w: event_id is required", ErrInvalid)
	case r.Time.IsZero():
		return model.UsageEvent{}, fmt.Errorf("%w: time is required", ErrInvalid)
	case e.Time.After(now.Add(maxSkew)):
		return model.UsageEvent{}, fmt.Errorf("%w: time is in the future", ErrInvalid)
	case e.Model == "":
		return model.UsageEvent{}, fmt.Errorf("%w: model is required", ErrInvalid)
	case e.InputTokens < 0 || e.OutputTokens < 0 || e.CachedTokens < 0 || e.DurationMs < 0:
		return model.UsageEvent{}, fmt.Errorf("%w: counts must not be negative", ErrInvalid)
	case e.CachedTokens > e.InputTokens:
		return model.UsageEvent{}, fmt.Errorf("%w: cached_tokens exceed input_tokens", ErrInvalid)
	}
	for _, s := range []string{e.EventID, e.Provider, e.Model, e.Deployment, e.CustomerID, e.Feature} {
		if len(s) > MaxTagLen || !utf8.ValidString(s) {
			return model.UsageEvent{}, fmt.Errorf("%w: field too long or not UTF-8", ErrInvalid)
		}
	}
	return e, nil
}

// GPUSample validates one GPU scrape.
func GPUSample(s model.GPUSample, now time.Time) (model.GPUSample, error) {
	s.Time = s.Time.UTC()
	s.Node = strings.TrimSpace(s.Node)
	s.GPUUUID = strings.TrimSpace(s.GPUUUID)
	s.Deployment = strings.TrimSpace(s.Deployment)
	switch {
	case s.GPUUUID == "":
		return model.GPUSample{}, fmt.Errorf("%w: gpu_uuid is required", ErrInvalid)
	case s.Time.IsZero():
		return model.GPUSample{}, fmt.Errorf("%w: time is required", ErrInvalid)
	case s.Time.After(now.Add(maxSkew)):
		return model.GPUSample{}, fmt.Errorf("%w: time is in the future", ErrInvalid)
	case s.Busy < 0 || s.Busy > 1 || s.Busy != s.Busy: // last check rejects NaN
		return model.GPUSample{}, fmt.Errorf("%w: busy must be between 0 and 1", ErrInvalid)
	}
	for _, v := range []string{s.Node, s.GPUUUID, s.Deployment} {
		if len(v) > MaxTagLen || !utf8.ValidString(v) {
			return model.GPUSample{}, fmt.Errorf("%w: field too long or not UTF-8", ErrInvalid)
		}
	}
	return s, nil
}

// canonical lower-cases names so "GPT-4o" and "gpt-4o" price the same.
func canonical(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func orUnknown(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return model.Unknown
	}
	return s
}
