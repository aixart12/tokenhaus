// SPDX-License-Identifier: AGPL-3.0-only

package cost

import (
	"errors"
	"slices"
	"testing"
)

func TestSplit(t *testing.T) {
	tests := []struct {
		name    string
		total   MicroUSD
		weights []int64
		want    []MicroUSD
		wantErr error
	}{
		{name: "even", total: 100, weights: []int64{1, 1}, want: []MicroUSD{50, 50}},
		{name: "thirds keep every micro-dollar", total: 100, weights: []int64{1, 1, 1}, want: []MicroUSD{34, 33, 33}},
		{name: "largest remainder wins", total: 10, weights: []int64{1, 2, 4}, want: []MicroUSD{1, 3, 6}},
		{name: "zero weight gets nothing", total: 7, weights: []int64{0, 3}, want: []MicroUSD{0, 7}},
		{name: "zero total", total: 0, weights: []int64{5, 5}, want: []MicroUSD{0, 0}},
		{name: "big numbers do not overflow", total: 9_000_000_000_000, weights: []int64{3_000_000_000, 6_000_000_000},
			want: []MicroUSD{3_000_000_000_000, 6_000_000_000_000}},
		{name: "all zero weights", total: 1, weights: []int64{0, 0}, wantErr: ErrNoWeight},
		{name: "negative weight", total: 1, weights: []int64{-1, 2}, wantErr: ErrNegative},
		{name: "negative total", total: -1, weights: []int64{1}, wantErr: ErrNegative},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Split(tc.total, tc.weights)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
			if err == nil {
				var sum MicroUSD
				for _, p := range got {
					sum += p
				}
				if sum != tc.total {
					t.Errorf("parts sum to %d, want %d", sum, tc.total)
				}
			}
		})
	}
}

func TestRequestCost(t *testing.T) {
	price := Price{InputPerMTok: 3_000_000, OutputPerMTok: 15_000_000}
	cached := MicroUSD(300_000)
	tests := []struct {
		name            string
		cachedPrice     *MicroUSD
		in, cached, out int64
		want            MicroUSD
		wantErr         bool
	}{
		{name: "matches APICost without cache", in: 1_000, out: 500, want: 10_500},
		{name: "cached at discount", cachedPrice: &cached, in: 1_000_000, cached: 500_000, want: 1_500_000 + 150_000},
		{name: "cached without cache price pays input price", in: 1_000_000, cached: 500_000, want: 3_000_000},
		{name: "rounds half up", in: 1, out: 0, want: 3},
		{name: "cached above input", in: 1, cached: 2, wantErr: true},
		{name: "negative", in: -1, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := RequestCost(price, tc.cachedPrice, tc.in, tc.cached, tc.out)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("got %d, want %d", got, tc.want)
			}
		})
	}
}
