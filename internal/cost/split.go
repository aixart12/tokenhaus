// SPDX-License-Identifier: AGPL-3.0-only

package cost

import (
	"errors"
	"math/bits"
	"sort"
)

// ErrNoWeight is returned by Split when every weight is zero.
var ErrNoWeight = errors.New("weights sum to zero")

// Split divides total in proportion to weights using largest-remainder
// rounding, so the parts always sum to exactly total. Ties go to the earlier
// index, which keeps the result deterministic.
func Split(total MicroUSD, weights []int64) ([]MicroUSD, error) {
	if total < 0 {
		return nil, ErrNegative
	}
	var sum uint64
	for _, w := range weights {
		if w < 0 {
			return nil, ErrNegative
		}
		var carry uint64
		sum, carry = bits.Add64(sum, uint64(w), 0)
		if carry != 0 {
			return nil, errors.New("weights overflow")
		}
	}
	if sum == 0 {
		return nil, ErrNoWeight
	}

	parts := make([]MicroUSD, len(weights))
	rems := make([]uint64, len(weights))
	var given uint64
	for i, w := range weights {
		// total*w can exceed 64 bits, so use a 128-bit product.
		hi, lo := bits.Mul64(uint64(total), uint64(w)) //nolint:gosec // total and w checked non-negative above
		q, r := bits.Div64(hi, lo, sum)                // q <= total, so it cannot overflow
		parts[i] = MicroUSD(q)                         //nolint:gosec // q <= total, which fits in int64
		rems[i] = r
		given += q
	}

	left := uint64(total) - given //nolint:gosec // total checked non-negative; left < len(weights)
	order := make([]int, len(weights))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return rems[order[a]] > rems[order[b]] })
	for _, i := range order[:left] {
		parts[i]++
	}
	return parts, nil
}

// RequestCost prices one request. cached is the part of in that was served
// from a prompt cache; it is charged at cachedPerMTok when that is not nil,
// and at the input price otherwise. Rounds once, at the end.
func RequestCost(p Price, cachedPerMTok *MicroUSD, in, cached, out int64) (MicroUSD, error) {
	if in < 0 || cached < 0 || out < 0 || p.InputPerMTok < 0 || p.OutputPerMTok < 0 {
		return 0, ErrNegative
	}
	if cached > in {
		return 0, errors.New("cached tokens exceed input tokens")
	}
	cachedPrice := p.InputPerMTok
	if cachedPerMTok != nil {
		if *cachedPerMTok < 0 {
			return 0, ErrNegative
		}
		cachedPrice = *cachedPerMTok
	}
	// Sum in micro-USD x tokens using 128 bits, then divide by 1e6 once.
	var hi, lo uint64
	add := func(tokens int64, price MicroUSD) {
		h, l := bits.Mul64(uint64(tokens), uint64(price)) //nolint:gosec // tokens and price checked non-negative above
		var c uint64
		lo, c = bits.Add64(lo, l, 0)
		hi += h + c
	}
	add(in-cached, p.InputPerMTok)
	add(cached, cachedPrice)
	add(out, p.OutputPerMTok)
	if hi >= 1_000_000 {
		return 0, errors.New("cost overflows int64")
	}
	q, r := bits.Div64(hi, lo, 1_000_000)
	if r >= 500_000 { // round half up
		q++
	}
	if q > 1<<63-1 {
		return 0, errors.New("cost overflows int64")
	}
	return MicroUSD(q), nil
}
