package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDefaultIsValid(t *testing.T) {
	cfg := Default()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}
	if cfg.Addr != DefaultAddr || cfg.DBPath != DefaultDBPath || cfg.CheckInterval != DefaultCheckInterval {
		t.Fatalf("defaults = %+v", cfg)
	}
}

func TestApplyEnv(t *testing.T) {
	env := map[string]string{
		"CES_SERVER_ADDR":             "127.0.0.1:9090",
		"CES_SERVER_DB":               "/tmp/ces.db",
		"CES_SERVER_ADMIN_TOKEN":      "secret",
		"CES_SERVER_ADMIN_TOKEN_FILE": "/tmp/ces.token",
		"CES_SERVER_PUBLIC_URL":       "https://ces.example.com",
		"CES_SERVER_CHECK_INTERVAL":   "15m",
		"CES_SERVER_TIMEOUT":          "10m",
		"CES_SERVER_SECURE_COOKIES":   "true",
	}
	cfg, err := ApplyEnv(Default(), func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("ApplyEnv: %v", err)
	}
	if cfg.Addr != "127.0.0.1:9090" || cfg.DBPath != "/tmp/ces.db" || cfg.AdminToken != "secret" ||
		cfg.AdminTokenFile != "/tmp/ces.token" || cfg.PublicURL != "https://ces.example.com" ||
		cfg.CheckInterval != 15*time.Minute || cfg.Timeout != 10*time.Minute || !cfg.SecureCookies {
		t.Fatalf("config = %+v", cfg)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid config: %v", err)
	}
}

func TestApplyEnvRejectsBadInterval(t *testing.T) {
	_, err := ApplyEnv(Default(), func(k string) string {
		if k == "CES_SERVER_CHECK_INTERVAL" {
			return "soon"
		}
		return ""
	})
	if err == nil {
		t.Fatal("expected error for bad interval")
	}
}

func TestValidateRejectsBadConfig(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*Config)
	}{
		{"empty addr", func(c *Config) { c.Addr = "" }},
		{"bad addr", func(c *Config) { c.Addr = "not-an-address" }},
		{"bad port", func(c *Config) { c.Addr = "127.0.0.1:99999" }},
		{"empty db", func(c *Config) { c.DBPath = "" }},
		{"negative interval", func(c *Config) { c.CheckInterval = -time.Minute }},
		{"bad public url", func(c *Config) { c.PublicURL = "ftp://example.com" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Default()
			tc.mut(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatalf("expected validation error for %+v", cfg)
			}
		})
	}
}

func TestResolveAdminToken(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "admin.token")

	if token, err := ResolveAdminToken("env-token", path); err != nil || token != "env-token" {
		t.Fatalf("env token = %q, %v", token, err)
	}
	if _, err := ResolveAdminToken("", path); err == nil {
		t.Fatal("missing token file should error")
	}

	if err := os.WriteFile(path, []byte("file-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	token, err := ResolveAdminToken("", path)
	if err != nil || token != "file-token" {
		t.Fatalf("file token = %q, %v", token, err)
	}

	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveAdminToken("", path); err == nil || !strings.Contains(err.Error(), "0600") {
		t.Fatalf("insecure token file error = %v", err)
	}

	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("  \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveAdminToken("", path); err == nil {
		t.Fatal("empty token file should error")
	}
}

func TestWriteAdminTokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "admin.token")
	if err := WriteAdminTokenFile(path, "ces_admin_abc"); err != nil {
		t.Fatalf("write token file: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %04o, want 0600", info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(data)) != "ces_admin_abc" {
		t.Fatalf("content = %q", string(data))
	}
	if err := WriteAdminTokenFile(path, "another"); err == nil {
		t.Fatal("expected error overwriting existing token file")
	}
}
