// SPDX-License-Identifier: AGPL-3.0-only

package query

import (
	"errors"
	"slices"
	"testing"
)

func TestParse(t *testing.T) {
	const from, to = "2026-12-01T00:00:00Z", "2026-12-02T00:00:00Z"
	tests := []struct {
		name          string
		from, to, grp string
		want          []string
		wantErr       bool
	}{
		{name: "no grouping", from: from, to: to},
		{name: "dedupes and trims", from: from, to: to, grp: "customer, model,customer", want: []string{"customer", "model"}},
		{name: "unknown dimension", from: from, to: to, grp: "customer;drop table", wantErr: true},
		{name: "bad time", from: "yesterday", to: to, wantErr: true},
		{name: "reversed", from: to, to: from, wantErr: true},
		{name: "too long", from: "2020-01-01T00:00:00Z", to: to, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, err := Parse(tc.from, tc.to, tc.grp)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if err != nil && !errors.Is(err, ErrBadQuery) {
				t.Errorf("err does not wrap ErrBadQuery")
			}
			if !slices.Equal(f.GroupBy, tc.want) {
				t.Errorf("group by %v, want %v", f.GroupBy, tc.want)
			}
		})
	}
}
