package config

import (
	"errors"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Server   ServerConfig    `yaml:"server"`
	Storage  StorageConfig   `yaml:"storage"`
	Auth     AuthConfig      `yaml:"auth"`
	Webhooks []WebhookConfig `yaml:"webhooks"`
	CORS     CORSConfig      `yaml:"cors"`
}

type ServerConfig struct {
	Port         int    `yaml:"port"`
	StaleTimeout string `yaml:"stale_timeout"` // e.g. "5m", "0" to disable
}

// ParsedStaleTimeout returns the configured stale timeout duration, or 0 if disabled.
func (s ServerConfig) ParsedStaleTimeout() time.Duration {
	if s.StaleTimeout == "" {
		return 5 * time.Minute
	}
	if s.StaleTimeout == "0" || s.StaleTimeout == "off" {
		return 0
	}
	d, err := time.ParseDuration(s.StaleTimeout)
	if err != nil || d < 0 {
		return 5 * time.Minute
	}
	return d
}

type StorageConfig struct {
	Driver        string         `yaml:"driver"`
	RetentionDays int            `yaml:"retention_days"` // 0 = keep forever
	SQLite        SQLiteConfig   `yaml:"sqlite"`
	Postgres      PostgresConfig `yaml:"postgres"`
}

type SQLiteConfig struct {
	Path string `yaml:"path"`
}

type PostgresConfig struct {
	DSN string `yaml:"dsn"`
}

type AuthConfig struct {
	APIKeys      []APIKey `yaml:"api_keys"`
	DashboardKey string   `yaml:"dashboard_key"`
}

type APIKey struct {
	Name string `yaml:"name"`
	Key  string `yaml:"key"`
}

type CORSConfig struct {
	AllowedOrigins []string `yaml:"allowed_origins"`
}

type WebhookConfig struct {
	URL    string   `yaml:"url"`
	Format string   `yaml:"format"` // "raw" (default), "slack", "discord", "ntfy"
	Secret string   `yaml:"secret"` // optional HMAC-SHA256 signing secret
	Events []string `yaml:"events"`
	Filter struct {
		PassedOnly bool `yaml:"passed_only"`
	} `yaml:"filter"`
}

func defaults() Config {
	return Config{
		Server: ServerConfig{
			Port:         8080,
			StaleTimeout: "5m",
		},
		Storage: StorageConfig{
			Driver: "sqlite",
			SQLite: SQLiteConfig{
				Path: "./ralph-hub.db",
			},
		},
		CORS: CORSConfig{
			AllowedOrigins: []string{"http://localhost:3000"},
		},
	}
}

func Load(path string) (Config, error) {
	cfg := defaults()
	if path == "" {
		return cfg, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, err
	}

	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}

	return cfg, nil
}
