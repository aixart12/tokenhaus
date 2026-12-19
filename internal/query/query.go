// SPDX-License-Identifier: AGPL-3.0-only

// Package query defines cost questions and validates them before they reach
// storage.
package query

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// MaxRange is the longest time range one query may cover.
const MaxRange = 400 * 24 * time.Hour

// Dimensions that costs can be grouped by.
const (
	Customer = "customer"
	Feature  = "feature"
	Model    = "model"
	Provider = "provider"
)

var dimensions = []string{Customer, Feature, Model, Provider}

// ErrBadQuery wraps every validation failure.
var ErrBadQuery = errors.New("bad cost query")

// Filter is one cost question: total cost between From (inclusive) and To
// (exclusive), grouped by zero or more dimensions.
type Filter struct {
	From, To time.Time
	GroupBy  []string
}

// Row is one group of the answer. Money is micro-USD.
type Row struct {
	Customer     string `json:"customer,omitempty"`
	Feature      string `json:"feature,omitempty"`
	Model        string `json:"model,omitempty"`
	Provider     string `json:"provider,omitempty"`
	APICost      int64  `json:"api_cost_musd"`
	GPUCost      int64  `json:"gpu_cost_musd"`
	TotalCost    int64  `json:"total_cost_musd"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	Requests     int64  `json:"requests"`
	// UnknownCostRequests counts API requests with no matching price. Their
	// cost is missing from APICost, not zero.
	UnknownCostRequests int64 `json:"unknown_cost_requests"`
}

// Parse builds a Filter from query-string values. groupBy is a comma list.
func Parse(from, to, groupBy string) (Filter, error) {
	var f Filter
	var err error
	if f.From, err = time.Parse(time.RFC3339, from); err != nil {
		return Filter{}, fmt.Errorf("%w: from must be RFC 3339", ErrBadQuery)
	}
	if f.To, err = time.Parse(time.RFC3339, to); err != nil {
		return Filter{}, fmt.Errorf("%w: to must be RFC 3339", ErrBadQuery)
	}
	if !f.To.After(f.From) {
		return Filter{}, fmt.Errorf("%w: to must be after from", ErrBadQuery)
	}
	if f.To.Sub(f.From) > MaxRange {
		return Filter{}, fmt.Errorf("%w: range is longer than 400 days", ErrBadQuery)
	}
	for _, d := range strings.Split(groupBy, ",") {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		if !slices.Contains(dimensions, d) {
			return Filter{}, fmt.Errorf("%w: cannot group by %q", ErrBadQuery, d)
		}
		if !slices.Contains(f.GroupBy, d) {
			f.GroupBy = append(f.GroupBy, d)
		}
	}
	return f, nil
}
