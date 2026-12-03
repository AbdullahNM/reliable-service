package main

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"time"
)

type config struct {
	appAddr         string
	metricsAddr     string
	version         string
	rate            float64
	burst           int
	maxClients      int
	idleTTL         time.Duration
	drainDelay      time.Duration
	shutdownTimeout time.Duration
}

func loadConfig() (config, error) {
	cfg := config{
		appAddr: env("APP_ADDR", ":8080"), metricsAddr: env("METRICS_ADDR", ":9090"),
		version: env("VERSION", "dev"),
	}
	rate, err := strconv.ParseFloat(env("RATE_LIMIT_RPS", "10"), 64)
	if err != nil || math.IsNaN(rate) || rate < 0.01 || rate > 1e6 {
		return config{}, fmt.Errorf("RATE_LIMIT_RPS must be between 0.01 and 1000000")
	}
	cfg.rate = rate
	if cfg.burst, err = positiveInt("RATE_LIMIT_BURST", "20"); err != nil {
		return config{}, err
	}
	if cfg.maxClients, err = positiveInt("RATE_LIMIT_MAX_CLIENTS", "4096"); err != nil {
		return config{}, err
	}
	if cfg.idleTTL, err = duration("RATE_LIMIT_IDLE_TTL", "5m", time.Second); err != nil {
		return config{}, err
	}
	if cfg.drainDelay, err = duration("DRAIN_DELAY", "3s", 0); err != nil {
		return config{}, err
	}
	if cfg.shutdownTimeout, err = duration("SHUTDOWN_TIMEOUT", "8s", time.Millisecond); err != nil {
		return config{}, err
	}
	return cfg, nil
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func positiveInt(name, fallback string) (int, error) {
	value, err := strconv.ParseInt(env(name, fallback), 10, 32)
	if err != nil || value < 1 {
		return 0, fmt.Errorf("%s must be a positive integer up to %d", name, math.MaxInt32)
	}
	return int(value), nil
}

func duration(name, fallback string, minimum time.Duration) (time.Duration, error) {
	value, err := time.ParseDuration(env(name, fallback))
	if err != nil || value < minimum {
		return 0, fmt.Errorf("%s must be a duration of at least %s", name, minimum)
	}
	return value, nil
}
