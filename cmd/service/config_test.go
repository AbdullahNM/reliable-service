package main

import (
	"strings"
	"testing"
	"time"
)

func TestLoadConfigRejectsInvalidLimits(t *testing.T) {
	for _, env := range []struct {
		name  string
		value string
	}{
		{"RATE_LIMIT_RPS", "NaN"},
		{"RATE_LIMIT_RPS", "+Inf"},
		{"RATE_LIMIT_RPS", "1e-320"},
		{"RATE_LIMIT_BURST", "0"},
		{"RATE_LIMIT_MAX_CLIENTS", "-1"},
		{"RATE_LIMIT_IDLE_TTL", "0s"},
		{"DRAIN_DELAY", "-1s"},
		{"SHUTDOWN_TIMEOUT", "0s"},
	} {
		t.Run(env.name+"="+env.value, func(t *testing.T) {
			t.Setenv(env.name, env.value)
			if _, err := loadConfig(); err == nil || !strings.Contains(err.Error(), env.name) {
				t.Fatalf("got %v, want a validation error for %s", err, env.name)
			}
		})
	}
}

func TestLoadConfigReadsOverrides(t *testing.T) {
	t.Setenv("DRAIN_DELAY", "0s")
	t.Setenv("RATE_LIMIT_IDLE_TTL", "45s")
	t.Setenv("RATE_LIMIT_RPS", "1.5")
	t.Setenv("VERSION", "test-release")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.drainDelay != 0 || cfg.idleTTL != 45*time.Second || cfg.rate != 1.5 || cfg.version != "test-release" {
		t.Errorf("overrides were not applied, got %#v", cfg)
	}
}
