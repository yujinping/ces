package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yujinping/ces/ces-cli/internal/config"
)

type testDeps struct {
	stdout *bytes.Buffer
	stderr *bytes.Buffer
	deps   Dependencies
	home   string
}

func newTestDeps(t *testing.T) testDeps {
	t.Helper()
	home := t.TempDir()
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	deps := Dependencies{
		Stdout:    stdout,
		Stderr:    stderr,
		LookupEnv: func(string) (string, bool) { return "", false },
		HomeDir:   func() (string, error) { return home, nil },
		Version:   "1.2.3",
	}
	return testDeps{stdout: stdout, stderr: stderr, deps: deps, home: home}
}

func (td testDeps) run(args ...string) int {
	return Run(context.Background(), args, td.deps)
}

func TestVersion(t *testing.T) {
	td := newTestDeps(t)
	if code := td.run("version"); code != 0 {
		t.Fatalf("version exit = %d", code)
	}
	if !strings.Contains(td.stdout.String(), "1.2.3") {
		t.Fatalf("stdout = %q", td.stdout.String())
	}
}

func TestVersionRejectsArgs(t *testing.T) {
	td := newTestDeps(t)
	if code := td.run("version", "--json"); code != 2 {
		t.Fatalf("version --json exit = %d, want 2", code)
	}
}

func TestInitWritesConfigWithoutLeakingToken(t *testing.T) {
	td := newTestDeps(t)
	code := td.run("init", "--server", "https://ces.example.com", "--token", "secret-value")
	if code != 0 {
		t.Fatalf("init exit = %d, stderr=%q", code, td.stderr.String())
	}
	if strings.Contains(td.stdout.String()+td.stderr.String(), "secret-value") {
		t.Fatal("init output leaked token")
	}
	path := filepath.Join(td.home, ".config", "ces", "config.toml")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("config not written: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("config mode = %o, want 600", info.Mode().Perm())
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Server.URL != "https://ces.example.com" || cfg.Server.Token != "secret-value" {
		t.Fatalf("config = %+v", cfg)
	}
}

func TestInitDuplicateRequiresForce(t *testing.T) {
	td := newTestDeps(t)
	if code := td.run("init", "--server", "https://ces.example.com", "--token", "tok-1"); code != 0 {
		t.Fatalf("first init exit = %d", code)
	}
	if code := td.run("init", "--server", "https://ces.example.com", "--token", "tok-2"); code != 2 {
		t.Fatalf("duplicate init exit = %d, want 2", code)
	}
	if !strings.Contains(td.stderr.String(), "--force") {
		t.Fatalf("stderr = %q, want --force hint", td.stderr.String())
	}
	path := filepath.Join(td.home, ".config", "ces", "config.toml")
	cfg, _ := config.Load(path)
	if cfg.Server.Token != "tok-1" {
		t.Fatalf("duplicate init changed config: %q", cfg.Server.Token)
	}
	td.stdout.Reset()
	td.stderr.Reset()
	if code := td.run("init", "--server", "https://ces.example.com", "--token", "tok-2", "--force"); code != 0 {
		t.Fatalf("force init exit = %d, stderr=%q", code, td.stderr.String())
	}
	cfg, _ = config.Load(path)
	if cfg.Server.Token != "tok-2" {
		t.Fatalf("force init did not replace config: %q", cfg.Server.Token)
	}
}

func TestInitRequiresServerAndToken(t *testing.T) {
	td := newTestDeps(t)
	if code := td.run("init", "--server", "https://ces.example.com"); code != 2 {
		t.Fatalf("init without token exit = %d, want 2", code)
	}
	if code := td.run("init", "--token", "t"); code != 2 {
		t.Fatalf("init without server exit = %d, want 2", code)
	}
	if code := td.run("init", "--server", "ftp://x", "--token", "t"); code != 2 {
		t.Fatalf("init with bad url exit = %d, want 2", code)
	}
}

func TestUnknownAndLegacyCommandsExit2(t *testing.T) {
	cases := [][]string{
		{},
		{"add"},
		{"update"},
		{"tool"},
		{"tool", "adopt"},
		{"self", "update"},
		{"help"},
		{"init", "--repo", "https://example.com/repo"},
		{"sync", "--root", "/tmp"},
		{"sync", "--repository", "x"},
		{"sync", "--ref", "main"},
		{"sync", "--dry-run", "--dry-run"},
		{"sync", "--json", "--json"},
		{"sync", "--unknown"},
		{"sync", "extra"},
		{"sync", "--dry-run=true"},
		{"init", "--server", "https://x", "--server", "https://y", "--token", "t"},
	}
	for _, args := range cases {
		td := newTestDeps(t)
		if code := td.run(args...); code != 2 {
			t.Errorf("Run(%v) = %d, want 2", args, code)
		}
	}
}
