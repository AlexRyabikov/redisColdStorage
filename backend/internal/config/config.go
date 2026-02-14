package config

import (
	"os"
	"strconv"
	"time"
)

type APIConfig struct {
	AppAddr     string
	DatabaseURL string
	RedisAddr   string
}

type WorkerConfig struct {
	DatabaseURL   string
	RedisAddr     string
	FlushInterval time.Duration
	BatchSize     int
	MetricsAddr   string
}

func APIFromEnv() APIConfig {
	return APIConfig{
		AppAddr:     envOrDefault("APP_ADDR", ":8080"),
		DatabaseURL: envOrDefault("DATABASE_URL", "postgres://clicker:clicker@localhost:5432/clicker?sslmode=disable"),
		RedisAddr:   envOrDefault("REDIS_ADDR", "localhost:6379"),
	}
}

func WorkerFromEnv() WorkerConfig {
	flushInterval := parseDurationOrDefault("FLUSH_INTERVAL", 3*time.Second)
	batchSize := parseIntOrDefault("FLUSH_BATCH_SIZE", 1000)
	if batchSize <= 0 {
		batchSize = 1000
	}

	return WorkerConfig{
		DatabaseURL:   envOrDefault("DATABASE_URL", "postgres://clicker:clicker@localhost:5432/clicker?sslmode=disable"),
		RedisAddr:     envOrDefault("REDIS_ADDR", "localhost:6379"),
		FlushInterval: flushInterval,
		BatchSize:     batchSize,
		MetricsAddr:   envOrDefault("METRICS_ADDR", ":8081"),
	}
}

func envOrDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func parseDurationOrDefault(key string, fallback time.Duration) time.Duration {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}

	parsed, err := time.ParseDuration(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func parseIntOrDefault(key string, fallback int) int {
	value := os.Getenv(key)
	if value == "" {
		return fallback
	}

	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return parsed
}
