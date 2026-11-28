package config_test

import (
	"testing"

	"github.com/zoranstankovic/gohunt/internal/config"
)

func TestLoad_DefaultsAndEnv(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://gohunt:gohunt@localhost:5432/gohunt?sslmode=disable")
	t.Setenv("PORT", "")
	t.Setenv("APP_ENV", "")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if cfg.Port != "8080" {
		t.Errorf("expected default Port 8080, got %q", cfg.Port)
	}
	if cfg.Env != "development" {
		t.Errorf("expected default Env development, got %q", cfg.Env)
	}
	if cfg.DatabaseURL != "postgres://gohunt:gohunt@localhost:5432/gohunt?sslmode=disable" {
		t.Errorf("unexpected DatabaseURL: %q", cfg.DatabaseURL)
	}
}

func TestLoad_CustomValues(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://user:pass@db:5432/prod")
	t.Setenv("PORT", "9090")
	t.Setenv("APP_ENV", "production")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if cfg.Port != "9090" {
		t.Errorf("expected Port 9090, got %q", cfg.Port)
	}
	if cfg.Env != "production" {
		t.Errorf("expected Env production, got %q", cfg.Env)
	}
}

func TestLoad_MissingDatabaseURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("PORT", "8080")

	_, err := config.Load()
	if err == nil {
		t.Fatal("expected error when DATABASE_URL is missing, got nil")
	}
}

func TestLoad_InvalidPort(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://gohunt:gohunt@localhost:5432/gohunt?sslmode=disable")
	t.Setenv("PORT", "not-a-port")

	_, err := config.Load()
	if err == nil {
		t.Fatal("expected error when PORT is invalid, got nil")
	}
}
