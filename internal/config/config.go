// Package config centralizes all runtime configuration, loaded from
// environment variables so the service is fully configurable without
// code changes.
package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"time"
)

type Config struct {
	GRPCPort int

	DBHost     string
	DBPort     int
	DBUser     string
	DBPassword string
	DBName     string
	DBSSLMode  string

	TrackerAddr   string
	EvaluatorAddr string

	SyncInterval time.Duration
}

func Load() (*Config, error) {
	cfg := &Config{
		GRPCPort:   getEnvInt("GRPC_PORT", 50053),
		DBHost:     getEnv("DB_HOST", "localhost"),
		DBPort:     getEnvInt("DB_PORT", 5432),
		DBUser:     getEnv("DB_USER", "postgres"),
		DBPassword: getEnv("DB_PASSWORD", "postgres"),
		DBName:     getEnv("DB_NAME", "tsx_history"),
		DBSSLMode:  getEnv("DB_SSLMODE", "disable"),

		TrackerAddr:   getEnv("TRACKER_ADDR", "localhost:50051"),
		EvaluatorAddr: getEnv("EVALUATOR_ADDR", "localhost:50052"),

		SyncInterval: getEnvDuration("SYNC_INTERVAL", 1*time.Hour),
	}

	if cfg.GRPCPort < 1 || cfg.GRPCPort > 65535 {
		return nil, fmt.Errorf("GRPC_PORT must be 1-65535, got %d", cfg.GRPCPort)
	}
	if cfg.DBPort < 1 || cfg.DBPort > 65535 {
		return nil, fmt.Errorf("DB_PORT must be 1-65535, got %d", cfg.DBPort)
	}
	if cfg.SyncInterval <= 0 {
		return nil, fmt.Errorf("SYNC_INTERVAL must be > 0, got %s", cfg.SyncInterval)
	}
	if cfg.SyncInterval > 24*time.Hour {
		return nil, fmt.Errorf("SYNC_INTERVAL must be <= 24h, got %s", cfg.SyncInterval)
	}
	if cfg.TrackerAddr == "" {
		return nil, fmt.Errorf("TRACKER_ADDR must not be empty")
	}
	if cfg.EvaluatorAddr == "" {
		return nil, fmt.Errorf("EVALUATOR_ADDR must not be empty")
	}

	return cfg, nil
}

func (c *Config) PostgresDSN() string {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(c.DBUser, c.DBPassword),
		Host:   fmt.Sprintf("%s:%d", c.DBHost, c.DBPort),
		Path:   c.DBName,
	}
	q := u.Query()
	q.Set("sslmode", c.DBSSLMode)
	u.RawQuery = q.Encode()
	return u.String()
}

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func getEnvDuration(key string, fallback time.Duration) time.Duration {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return fallback
}
