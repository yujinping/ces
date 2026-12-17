package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultPath(t *testing.T) {
	got, err := DefaultPath(func(k string) (string, bool) {
		if k == "XDG_CONFIG_HOME" {
			return "/tmp/xdg", true
		}
		return "", false
	}, "/home/me")
	if err != nil {
		t.Fatalf("DefaultPath() error = %v", err)
	}
	if want := filepath.Join("/tmp/xdg", "ces", "config.toml"); got != want {
		t.Fatalf("DefaultPath() = %q, want %q", got, want)
	}

	got, err = DefaultPath(func(string) (string, bool) { return "", false }, "/home/me")
	if err != nil {
		t.Fatalf("DefaultPath() error = %v", err)
	}
	if want := filepath.Join("/home/me", ".config", "ces", "config.toml"); got != want {
		t.Fatalf("DefaultPath() = %q, want %q", got, want)
	}
}

func TestLoadMinimal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	content := `
[server]
url = "https://ces.example.com"
token = "ces_dev_abc"

[machine]
name = "company-mbp"
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Server.URL != "https://ces.example.com" {
		t.Errorf("Server.URL = %q", cfg.Server.URL)
	}
	if cfg.Server.Token != "ces_dev_abc" {
		t.Errorf("Server.Token = %q", cfg.Server.Token)
	}
	if cfg.Machine.Name != "company-mbp" {
		t.Errorf("Machine.Name = %q", cfg.Machine.Name)
	}
}

func TestLoadRejectsInvalid(t *testing.T) {
	cases := map[string]string{
		"missing url":      "[server]\ntoken = \"t\"\n",
		"missing token":    "[server]\nurl = \"https://x.example.com\"\n",
		"non http scheme":  "[server]\nurl = \"ftp://x.example.com\"\ntoken = \"t\"\n",
		"no scheme":        "[server]\nurl = \"x.example.com\"\ntoken = \"t\"\n",
		"relative tools":   "[server]\nurl = \"https://x.example.com\"\ntoken = \"t\"\n[tools]\ndir = \"relative/dir\"\n",
		"relative install": "[server]\nurl = \"https://x.example.com\"\ntoken = \"t\"\n[install]\ndir = \"relative/dir\"\n",
		"old repository":   "[server]\nurl = \"https://x.example.com\"\ntoken = \"t\"\n[repository]\nrepo = \"git@github.com:x/y.git\"\n",
		"unknown key":      "[server]\nurl = \"https://x.example.com\"\ntoken = \"t\"\nunknown = 1\n",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Fatalf("Load() succeeded, want error")
			}
		})
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "nope.toml")); err == nil {
		t.Fatal("Load() succeeded for missing file")
	}
}

func TestWriteNew(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "ces", "config.toml")
	cfg := Config{
		Server:  ServerConfig{URL: "https://ces.example.com", Token: "tok-1"},
		Machine: MachineConfig{Name: "mbp"},
		Tools:   DirOverride{Dir: "/opt/ces/tools"},
	}
	if err := WriteNew(path, cfg, false); err != nil {
		t.Fatalf("WriteNew() error = %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("mode = %o, want 600", perm)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if loaded.Server.Token != "tok-1" || loaded.Machine.Name != "mbp" || loaded.Tools.Dir != "/opt/ces/tools" {
		t.Fatalf("round trip mismatch: %+v", loaded)
	}

	cfg.Server.Token = "tok-2"
	if err := WriteNew(path, cfg, false); !errors.Is(err, ErrConfigExists) {
		t.Fatalf("WriteNew() without force = %v, want ErrConfigExists", err)
	}
	loaded, _ = Load(path)
	if loaded.Server.Token != "tok-1" {
		t.Fatalf("config overwritten without force: %q", loaded.Server.Token)
	}

	if err := WriteNew(path, cfg, true); err != nil {
		t.Fatalf("WriteNew(force) error = %v", err)
	}
	loaded, _ = Load(path)
	if loaded.Server.Token != "tok-2" {
		t.Fatalf("force write did not replace token: %q", loaded.Server.Token)
	}
}

func TestWriteNewRejectsInvalid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	cfg := Config{Server: ServerConfig{URL: "not a url", Token: "x"}}
	err := WriteNew(path, cfg, false)
	if err == nil {
		t.Fatal("WriteNew() succeeded for invalid config")
	}
	if strings.Contains(err.Error(), "x") && strings.Contains(err.Error(), "token") {
		t.Fatalf("error leaks token: %v", err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("invalid config left a file behind")
	}
}
