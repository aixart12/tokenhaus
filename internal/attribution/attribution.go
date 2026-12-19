// SPDX-License-Identifier: AGPL-3.0-only

// Package attribution splits the cost of self-hosted GPUs between the
// customers, features and models they served, one 1-minute window at a time,
// and reports the rest as idle.
package attribution

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/aixart12/tokenhaus/internal/cost"
	"github.com/aixart12/tokenhaus/internal/model"
)

// WindowSize is the attribution window.
const WindowSize = time.Minute

// RateFunc returns a GPU's hourly rate in micro-USD at time t.
type RateFunc func(gpuUUID, node string, t time.Time) (int64, bool)

// Gap is a GPU whose cost for a window could not be computed.
type Gap struct {
	GPUUUID string
	Reason  string
}

// WindowCost returns what one minute of an hourly rate costs. Each minute
// gets floor(rate*(m+1)/60) - floor(rate*m/60), so the 60 minutes of an hour
// sum to exactly the hourly rate with no rounding drift.
func WindowCost(perHour int64, start time.Time) int64 {
	m := int64(start.UTC().Minute())
	return perHour*(m+1)/60 - perHour*m/60
}

type groupKey struct{ customer, feature, model string }

// Window computes the allocations for the window that starts at start.
// samples and events must already be limited to the window; events that are
// not self-hosted are ignored. Every GPU with samples and a rate produces rows
// that sum to exactly WindowCost.
func Window(start time.Time, samples []model.GPUSample, events []model.UsageEvent, rate RateFunc) ([]model.Allocation, []Gap) {
	type gpu struct {
		node, deployment string
		busySum          float64
		n                int
	}
	gpus := map[string]*gpu{}
	for _, s := range samples {
		g := gpus[s.GPUUUID]
		if g == nil {
			g = &gpu{}
			gpus[s.GPUUUID] = g
		}
		g.busySum += s.Busy
		g.n++
		if s.Node != "" {
			g.node = s.Node
		}
		if s.Deployment != "" {
			g.deployment = s.Deployment
		}
	}

	byDeployment := map[string]map[groupKey]int64{}
	for _, e := range events {
		if !e.SelfHosted() {
			continue
		}
		groups := byDeployment[e.Deployment]
		if groups == nil {
			groups = map[groupKey]int64{}
			byDeployment[e.Deployment] = groups
		}
		// Weight is input plus output tokens. Per-deployment weights are an
		// open question in the design and can be added here later.
		groups[groupKey{e.CustomerID, e.Feature, e.Model}] += e.InputTokens + e.OutputTokens
	}

	var rows []model.Allocation
	var gaps []Gap
	ids := make([]string, 0, len(gpus))
	for id := range gpus {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	for _, id := range ids {
		g := gpus[id]
		perHour, ok := rate(id, g.node, start)
		if !ok {
			gaps = append(gaps, Gap{GPUUUID: id, Reason: "no gpu rate"})
			continue
		}
		windowCost := WindowCost(perHour, start)
		busy := math.Max(0, math.Min(1, g.busySum/float64(g.n)))
		idle := int64(math.Round(float64(windowCost) * (1 - busy)))
		busyCost := windowCost - idle
		label := cmp.Or(g.deployment, id)

		row := func(k groupKey, c, w int64) model.Allocation {
			return model.Allocation{WindowStart: start, GPUUUID: id, CustomerID: k.customer,
				Feature: k.feature, Model: k.model, CostMUSD: c, Weight: w}
		}
		if idle > 0 {
			rows = append(rows, row(groupKey{model.Idle, model.Idle, label}, idle, 0))
		}
		if busyCost == 0 {
			continue
		}

		groups := byDeployment[g.deployment]
		if g.deployment == "" || len(groups) == 0 {
			// Busy but no requests we know of: keep the cost visible.
			rows = append(rows, row(groupKey{model.Unattributed, model.Unattributed, label}, busyCost, 0))
			continue
		}
		keys := make([]groupKey, 0, len(groups))
		for k := range groups {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, func(a, b groupKey) int {
			return cmp.Or(cmp.Compare(a.customer, b.customer), cmp.Compare(a.feature, b.feature), cmp.Compare(a.model, b.model))
		})
		weights := make([]int64, len(keys))
		for i, k := range keys {
			weights[i] = groups[k]
		}
		parts, err := cost.Split(cost.MicroUSD(busyCost), weights)
		if err != nil {
			// Only ErrNoWeight is possible here: requests with zero tokens.
			rows = append(rows, row(groupKey{model.Unattributed, model.Unattributed, label}, busyCost, 0))
			continue
		}
		for i, k := range keys {
			if parts[i] > 0 {
				rows = append(rows, row(k, int64(parts[i]), weights[i]))
			}
		}
	}
	return rows, gaps
}
