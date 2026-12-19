// SPDX-License-Identifier: AGPL-3.0-only

// Package config reads server settings from the environment.
package config

import (
	"errors"
	"fmt"
	"os"
	"time"
)

// Config is the server's settings.
type Config struct {
	DatabaseURL         string        // TOKENHAUS_DATABASE_URL, required
	Listen              string        // TOKENHAUS_LISTEN, default ":8080"
	APIKey              string        // TOKENHAUS_API_KEY, optional bearer key
	AttributionInterval time.Duration // TOKENHAUS_ATTRIBUTION_INTERVAL, default 1m
	AttributionLateness time.Duration // TOKENHAUS_ATTRIBUTION_LATENESS, default 3m
}

// FromEnv reads Config using getenv (os.Getenv when nil).
func FromEnv(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	c := Config{
		DatabaseURL:         getenv("TOKENHAUS_DATABASE_URL"),
		Listen:              getenv("TOKENHAUS_LISTEN"),
		APIKey:              getenv("TOKENHAUS_API_KEY"),
		AttributionInterval: time.Minute,
		AttributionLateness: 3 * time.Minute,
	}
	if c.DatabaseURL == "" {
		return Config{}, errors.New("TOKENHAUS_DATABASE_URL is required")
	}
	if c.Listen == "" {
		c.Listen = ":8080"
	}
	for _, d := range []struct {
		key string
		dst *time.Duration
	}{
		{"TOKENHAUS_ATTRIBUTION_INTERVAL", &c.AttributionInterval},
		{"TOKENHAUS_ATTRIBUTION_LATENESS", &c.AttributionLateness},
	} {
		v := getenv(d.key)
		if v == "" {
			continue
		}
		parsed, err := time.ParseDuration(v)
		if err != nil || parsed < 0 {
			return Config{}, fmt.Errorf("%s: want a duration such as 1m, got %q", d.key, v)
		}
		*d.dst = parsed
	}
	if c.AttributionInterval == 0 {
		return Config{}, errors.New("TOKENHAUS_ATTRIBUTION_INTERVAL must be positive")
	}
	return c, nil
}
