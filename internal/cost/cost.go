// SPDX-License-Identifier: AGPL-3.0-only

// Package cost turns token counts and GPU time into money.
// All money values are integer micro-USD (1 USD = 1,000,000).
package cost

import (
	"errors"
	"math"
)

// MicroUSD is an amount of money in millionths of a US dollar.
type MicroUSD int64

// ErrNegative is returned when a token count or price is negative.
var ErrNegative = errors.New("negative value")

// Price is a model's price in micro-USD per million tokens.
type Price struct {
	InputPerMTok  MicroUSD
	OutputPerMTok MicroUSD
}

// APICost returns the cost of one request to a priced API model.
func APICost(p Price, inputTokens, outputTokens int64) (MicroUSD, error) {
	if inputTokens < 0 || outputTokens < 0 || p.InputPerMTok < 0 || p.OutputPerMTok < 0 {
		return 0, ErrNegative
	}
	in := float64(inputTokens) * float64(p.InputPerMTok) / 1e6
	out := float64(outputTokens) * float64(p.OutputPerMTok) / 1e6
	return MicroUSD(math.Round(in + out)), nil
}

// GPUSplit is the result of attributing a GPU's cost for one time window.
type GPUSplit struct {
	Customer MicroUSD // share of busy cost for this customer
	Idle     MicroUSD // cost of the GPU sitting idle in the window
}

// AttributeGPU splits a GPU's cost for a window.
// windowCost is what the GPU cost for the whole window, busy is the busy
// fraction in [0,1], and customerTokens/totalTokens is the customer's share
// of tokens served in the window.
func AttributeGPU(windowCost MicroUSD, busy float64, customerTokens, totalTokens int64) (GPUSplit, error) {
	if windowCost < 0 || customerTokens < 0 || totalTokens < 0 {
		return GPUSplit{}, ErrNegative
	}
	if customerTokens > totalTokens {
		return GPUSplit{}, errors.New("customer tokens exceed total tokens")
	}
	busy = math.Max(0, math.Min(1, busy))
	idle := MicroUSD(math.Round(float64(windowCost) * (1 - busy)))
	var customer MicroUSD
	if totalTokens > 0 {
		busyCost := float64(windowCost) * busy
		customer = MicroUSD(math.Round(busyCost * float64(customerTokens) / float64(totalTokens)))
	}
	return GPUSplit{Customer: customer, Idle: idle}, nil
}
