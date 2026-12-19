// SPDX-License-Identifier: AGPL-3.0-only

package config

import (
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestFromEnv(t *testing.T) {
	c, err := FromEnv(env(map[string]string{"TOKENHAUS_DATABASE_URL": "postgres://x"})) //nolint:gosec // G101: test fixture URL, no credentials
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":8080" || c.AttributionInterval != time.Minute || c.AttributionLateness != 3*time.Minute {
		t.Errorf("defaults wrong: %+v", c)
	}
	tests := []struct {
		name string
		env  map[string]string
	}{
		{name: "missing database url", env: map[string]string{}},
		{name: "bad duration", env: map[string]string{"TOKENHAUS_DATABASE_URL": "x", "TOKENHAUS_ATTRIBUTION_INTERVAL": "soon"}},
		{name: "zero interval", env: map[string]string{"TOKENHAUS_DATABASE_URL": "x", "TOKENHAUS_ATTRIBUTION_INTERVAL": "0s"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := FromEnv(env(tc.env)); err == nil {
				t.Error("want error")
			}
		})
	}
}
