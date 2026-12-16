// SPDX-License-Identifier: AGPL-3.0-only

package cost

import (
	"errors"
	"testing"
)

func TestAPICost(t *testing.T) {
	price := Price{InputPerMTok: 3_000_000, OutputPerMTok: 15_000_000} // $3 / $15 per MTok
	tests := []struct {
		name    string
		in, out int64
		want    MicroUSD
		wantErr error
	}{
		{name: "zero tokens", want: 0},
		{name: "one million input", in: 1_000_000, want: 3_000_000},
		{name: "mixed", in: 1_000, out: 500, want: 3_000 + 7_500},
		{name: "negative input", in: -1, wantErr: ErrNegative},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := APICost(price, tc.in, tc.out)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("got %d, want %d", got, tc.want)
			}
		})
	}
}

func TestAttributeGPU(t *testing.T) {
	tests := []struct {
		name        string
		cost        MicroUSD
		busy        float64
		cust, total int64
		want        GPUSplit
		wantErr     bool
	}{
		{name: "half busy, quarter of tokens", cost: 2_000_000, busy: 0.5, cust: 25, total: 100,
			want: GPUSplit{Customer: 250_000, Idle: 1_000_000}},
		{name: "fully idle", cost: 1_000_000, busy: 0, cust: 0, total: 0,
			want: GPUSplit{Customer: 0, Idle: 1_000_000}},
		{name: "busy clamped above one", cost: 1_000_000, busy: 1.5, cust: 10, total: 10,
			want: GPUSplit{Customer: 1_000_000, Idle: 0}},
		{name: "customer above total", cost: 1, busy: 1, cust: 2, total: 1, wantErr: true},
		{name: "negative cost", cost: -1, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := AttributeGPU(tc.cost, tc.busy, tc.cust, tc.total)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
