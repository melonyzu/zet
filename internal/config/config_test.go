package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func base(t *testing.T) Config {
	t.Helper()
	return Config{
		Listen: "127.0.0.1:8080", PublicOrigin: "http://127.0.0.1:8080",
		DataDir: t.TempDir(), SessionTTL: "12h", DevHTTP: true,
	}
}

func TestConfigValidation(t *testing.T) {
	c := base(t)
	if err := c.Validate(); err != nil || c.TTL() != 12*time.Hour || c.SecureCookies() {
		t.Fatalf("valid development config rejected: %v", err)
	}
	tests := []struct {
		name string
		edit func(*Config)
	}{
		{"public bind", func(c *Config) { c.Listen = "0.0.0.0:8080" }},
		{"invalid port", func(c *Config) { c.Listen = "127.0.0.1:0" }},
		{"remote HTTP", func(c *Config) { c.PublicOrigin = "http://example.com:8080" }},
		{"wrong port", func(c *Config) { c.PublicOrigin = "http://127.0.0.1:8081" }},
		{"HTTP without opt-in", func(c *Config) { c.DevHTTP = false }},
		{"origin path", func(c *Config) { c.PublicOrigin += "/" }},
		{"origin credentials", func(c *Config) { c.PublicOrigin = "http://x@127.0.0.1:8080" }},
		{"origin query", func(c *Config) { c.PublicOrigin += "?x=1" }},
		{"TTL too short", func(c *Config) { c.SessionTTL = "1s" }},
		{"TTL too long", func(c *Config) { c.SessionTTL = "169h" }},
		{"relative data", func(c *Config) { c.DataDir = "data" }},
		{"root data", func(c *Config) { c.DataDir = "/" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := base(t)
			tt.edit(&c)
			if err := c.Validate(); err == nil {
				t.Fatal("invalid config accepted")
			}
		})
	}
}

func TestProductionAndLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "zet.json")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"public_origin":"https://zet.example.com","data_dir":"state"}`)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.DataDir != filepath.Join(dir, "state") || !c.SecureCookies() || c.Listen != "127.0.0.1:8080" {
		t.Fatalf("unexpected config: %+v", c)
	}
	for _, bad := range []string{
		`{"public_origin":"https://zet.example.com","extra":true}`,
		`{"public_origin":"https://zet.example.com"} {}`,
		`{"public_origin":"https://zet.example.com","data_dir":""}`,
	} {
		write(bad)
		if _, err := Load(path); err == nil {
			t.Fatalf("accepted invalid config: %s", bad)
		}
	}
}
