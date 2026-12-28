package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/portfolio/go-commerce-microservices/pkg/config"
)

type sampleConfig struct {
	Service struct {
		Name string `mapstructure:"name"`
	} `mapstructure:"service"`
	HTTP struct {
		Port int `mapstructure:"port"`
	} `mapstructure:"http"`
	Log struct {
		Level string `mapstructure:"level"`
	} `mapstructure:"log"`
}

func TestLoad_DefaultsYAMLAndEnvOverride(t *testing.T) {
	tmpDir := t.TempDir()
	cfgFile := filepath.Join(tmpDir, "config.yaml")

	yamlContent := `
service:
  name: order-service
http:
  port: 9090
`
	if err := os.WriteFile(cfgFile, []byte(yamlContent), 0o600); err != nil {
		t.Fatalf("write temp config: %v", err)
	}

	t.Setenv("HTTP_PORT", "8085")

	defaults := map[string]any{
		"service.name": "default-svc",
		"http.port":    8080,
		"log.level":    "info",
	}

	cfg, err := config.Load[sampleConfig](cfgFile, defaults)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.Service.Name != "order-service" {
		t.Errorf("expected service.name=order-service, got %q", cfg.Service.Name)
	}
	if cfg.HTTP.Port != 8085 {
		t.Errorf("expected http.port=8085 (env override), got %d", cfg.HTTP.Port)
	}
	if cfg.Log.Level != "info" {
		t.Errorf("expected log.level=info (default), got %q", cfg.Log.Level)
	}
}

func TestLoad_MissingConfigFileUsesDefaults(t *testing.T) {
	defaults := map[string]any{
		"service.name": "fallback-svc",
		"http.port":    8081,
		"log.level":    "debug",
	}

	cfg, err := config.Load[sampleConfig]("/nonexistent/config.yaml", defaults)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.Service.Name != "fallback-svc" {
		t.Errorf("expected fallback-svc, got %q", cfg.Service.Name)
	}
	if cfg.HTTP.Port != 8081 {
		t.Errorf("expected 8081, got %d", cfg.HTTP.Port)
	}
}
