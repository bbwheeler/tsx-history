package config

import (
	"strings"
	"testing"
	"time"
)

func TestLoad_Defaults(t *testing.T) {
	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.GRPCPort != 50053 {
		t.Errorf("GRPCPort = %d, want 50053", cfg.GRPCPort)
	}
	if cfg.DBHost != "localhost" {
		t.Errorf("DBHost = %q, want %q", cfg.DBHost, "localhost")
	}
	if cfg.DBPort != 5432 {
		t.Errorf("DBPort = %d, want 5432", cfg.DBPort)
	}
	if cfg.DBUser != "postgres" {
		t.Errorf("DBUser = %q, want %q", cfg.DBUser, "postgres")
	}
	if cfg.DBPassword != "postgres" {
		t.Errorf("DBPassword = %q, want %q", cfg.DBPassword, "postgres")
	}
	if cfg.DBName != "tsx_history" {
		t.Errorf("DBName = %q, want %q", cfg.DBName, "tsx_history")
	}
	if cfg.DBSSLMode != "disable" {
		t.Errorf("DBSSLMode = %q, want %q", cfg.DBSSLMode, "disable")
	}
	if cfg.TrackerAddr != "localhost:50051" {
		t.Errorf("TrackerAddr = %q, want %q", cfg.TrackerAddr, "localhost:50051")
	}
	if cfg.EvaluatorAddr != "localhost:50052" {
		t.Errorf("EvaluatorAddr = %q, want %q", cfg.EvaluatorAddr, "localhost:50052")
	}
	if cfg.SyncInterval != 1*time.Hour {
		t.Errorf("SyncInterval = %s, want %s", cfg.SyncInterval, 1*time.Hour)
	}
}

func TestLoad_CustomValues(t *testing.T) {
	env := map[string]string{
		"GRPC_PORT":       "9999",
		"DB_HOST":         "db.example.com",
		"DB_PORT":         "5433",
		"DB_USER":         "app",
		"DB_PASSWORD":     "secret",
		"DB_NAME":         "mydb",
		"DB_SSLMODE":      "require",
		"TRACKER_ADDR":    "tracker.example.com:50051",
		"EVALUATOR_ADDR":  "eval.example.com:50052",
		"SYNC_INTERVAL":   "30m",
	}
	for k, v := range env {
		t.Setenv(k, v)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.GRPCPort != 9999 {
		t.Errorf("GRPCPort = %d, want 9999", cfg.GRPCPort)
	}
	if cfg.DBHost != "db.example.com" {
		t.Errorf("DBHost = %q, want %q", cfg.DBHost, "db.example.com")
	}
	if cfg.DBPort != 5433 {
		t.Errorf("DBPort = %d, want 5433", cfg.DBPort)
	}
	if cfg.DBUser != "app" {
		t.Errorf("DBUser = %q, want %q", cfg.DBUser, "app")
	}
	if cfg.DBPassword != "secret" {
		t.Errorf("DBPassword = %q, want %q", cfg.DBPassword, "secret")
	}
	if cfg.DBName != "mydb" {
		t.Errorf("DBName = %q, want %q", cfg.DBName, "mydb")
	}
	if cfg.DBSSLMode != "require" {
		t.Errorf("DBSSLMode = %q, want %q", cfg.DBSSLMode, "require")
	}
	if cfg.TrackerAddr != "tracker.example.com:50051" {
		t.Errorf("TrackerAddr = %q, want %q", cfg.TrackerAddr, "tracker.example.com:50051")
	}
	if cfg.EvaluatorAddr != "eval.example.com:50052" {
		t.Errorf("EvaluatorAddr = %q, want %q", cfg.EvaluatorAddr, "eval.example.com:50052")
	}
	if cfg.SyncInterval != 30*time.Minute {
		t.Errorf("SyncInterval = %s, want %s", cfg.SyncInterval, 30*time.Minute)
	}
}

func TestLoad_InvalidInt(t *testing.T) {
	t.Setenv("GRPC_PORT", "not-a-number")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.GRPCPort != 50053 {
		t.Errorf("GRPCPort = %d, want 50053 (fallback)", cfg.GRPCPort)
	}
}

func TestLoad_InvalidDuration(t *testing.T) {
	t.Setenv("SYNC_INTERVAL", "not-a-duration")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.SyncInterval != 1*time.Hour {
		t.Errorf("SyncInterval = %s, want 1h (fallback)", cfg.SyncInterval)
	}
}

func TestPostgresDSN(t *testing.T) {
	cfg := &Config{
		DBUser:     "app",
		DBPassword: "s3cret",
		DBHost:     "db.local",
		DBPort:     5433,
		DBName:     "mydb",
		DBSSLMode:  "require",
	}
	want := "postgres://app:s3cret@db.local:5433/mydb?sslmode=require"
	if got := cfg.PostgresDSN(); got != want {
		t.Errorf("PostgresDSN() = %q, want %q", got, want)
	}
}

func TestPostgresDSN_SpecialChars(t *testing.T) {
	cfg := &Config{
		DBUser:     "app",
		DBPassword: "p@ss:word#1",
		DBHost:     "db.local",
		DBPort:     5432,
		DBName:     "mydb",
		DBSSLMode:  "disable",
	}
	got := cfg.PostgresDSN()
	if !strings.Contains(got, "app:p%40ss%3Aword%231@db.local") {
		t.Errorf("PostgresDSN() password not properly encoded: %q", got)
	}
}

func TestLoad_InvalidGRPCPort(t *testing.T) {
	t.Setenv("GRPC_PORT", "99999")
	_, err := Load()
	if err == nil {
		t.Fatal("expected error for out-of-range GRPC_PORT")
	}
}

func TestLoad_InvalidDBPort(t *testing.T) {
	t.Setenv("DB_PORT", "-1")
	_, err := Load()
	if err == nil {
		t.Fatal("expected error for negative DB_PORT")
	}
}

func TestLoad_SyncIntervalExceeds24h(t *testing.T) {
	t.Setenv("SYNC_INTERVAL", "25h")
	_, err := Load()
	if err == nil {
		t.Fatal("expected error for SYNC_INTERVAL > 24h")
	}
}

func TestLoad_EmptyTrackerAddr(t *testing.T) {
	t.Setenv("TRACKER_ADDR", "")
	t.Setenv("EVALUATOR_ADDR", "localhost:50052")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Should fall back to default
	if cfg.TrackerAddr != "localhost:50051" {
		t.Errorf("TrackerAddr = %q, want default", cfg.TrackerAddr)
	}
}

func TestLoad_EmptyEvaluatorAddr(t *testing.T) {
	t.Setenv("EVALUATOR_ADDR", "")
	t.Setenv("TRACKER_ADDR", "localhost:50051")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Should fall back to default
	if cfg.EvaluatorAddr != "localhost:50052" {
		t.Errorf("EvaluatorAddr = %q, want default", cfg.EvaluatorAddr)
	}
}
