package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yujinping/ces/ces-server/internal/auth"
	"github.com/yujinping/ces/ces-server/internal/config"
	"github.com/yujinping/ces/ces-server/internal/store"
)

func testConfig(t *testing.T) config.Config {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Addr = "127.0.0.1:0"
	cfg.DBPath = filepath.Join(dir, "ces.db")
	cfg.AdminTokenFile = filepath.Join(dir, "admin.token")
	return cfg
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestEmbeddedStaticFSHasIndex(t *testing.T) {
	fsys, err := defaultStaticFS()
	if err != nil {
		t.Fatalf("defaultStaticFS: %v", err)
	}
	data, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		t.Fatalf("read embedded index.html: %v", err)
	}
	if !bytes.Contains(data, []byte(`id="root"`)) {
		t.Fatalf("embedded index.html unexpected: %s", string(data))
	}
}

func readFile(fsys interface {
	Open(string) (interface{ Close() error }, error)
}, name string) ([]byte, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return os.ReadFile(name)
}

func TestInitServerWritesTokenAndRejectsDuplicate(t *testing.T) {
	cfg := testConfig(t)
	ctx := context.Background()
	token, err := initServer(ctx, cfg)
	if err != nil {
		t.Fatalf("initServer: %v", err)
	}
	if !strings.HasPrefix(token, "ces_admin_") {
		t.Fatalf("token = %q", token)
	}
	info, err := os.Stat(cfg.AdminTokenFile)
	if err != nil {
		t.Fatalf("stat token file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("token file mode = %04o, want 0600", info.Mode().Perm())
	}
	fileToken, err := config.ResolveAdminToken("", cfg.AdminTokenFile)
	if err != nil || fileToken != token {
		t.Fatalf("token file content mismatch: %q, %v", fileToken, err)
	}
	st, err := store.Open(ctx, cfg.DBPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	stored, ok, err := st.AdminTokenHash(ctx)
	_ = st.Close()
	if err != nil || !ok || stored != auth.HashToken(token) {
		t.Fatalf("stored hash ok=%v err=%v", ok, err)
	}
	if stored == token {
		t.Fatal("database must not store the plaintext admin token")
	}

	if _, err := initServer(ctx, cfg); err == nil {
		t.Fatal("duplicate init must fail")
	}
	after, err := config.ResolveAdminToken("", cfg.AdminTokenFile)
	if err != nil || after != token {
		t.Fatal("duplicate init must not overwrite the token file")
	}
}

func TestInitServerRejectsExistingTokenFile(t *testing.T) {
	cfg := testConfig(t)
	if err := os.WriteFile(cfg.AdminTokenFile, []byte("preexisting\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := initServer(context.Background(), cfg); err == nil {
		t.Fatal("expected error when token file exists")
	}
}

func TestRunRequiresAdminToken(t *testing.T) {
	cfg := testConfig(t)
	err := Run(context.Background(), cfg, Dependencies{Logger: discardLogger()})
	if err == nil || !strings.Contains(err.Error(), "admin token") {
		t.Fatalf("missing admin token error = %v", err)
	}
}

func TestRunRejectsInsecureTokenFile(t *testing.T) {
	cfg := testConfig(t)
	if err := os.WriteFile(cfg.AdminTokenFile, []byte("ces_admin_x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(cfg.AdminTokenFile, 0o644); err != nil {
		t.Fatal(err)
	}
	err := Run(context.Background(), cfg, Dependencies{Logger: discardLogger()})
	if err == nil || !strings.Contains(err.Error(), "0600") {
		t.Fatalf("insecure token file error = %v", err)
	}
}

func TestRunRejectsInvalidListenAddress(t *testing.T) {
	cfg := testConfig(t)
	cfg.Addr = "not-an-addr"
	cfg.AdminToken = "admin-secret"
	if err := Run(context.Background(), cfg, Dependencies{Logger: discardLogger()}); err == nil {
		t.Fatal("expected invalid address error")
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestRunServesHealthzLoginAndSPA(t *testing.T) {
	cfg := testConfig(t)
	cfg.Addr = freeAddr(t)
	cfg.AdminToken = "admin-secret"
	cfg.CheckInterval = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, cfg, Dependencies{Logger: discardLogger()})
	}()

	base := "http://" + cfg.Addr
	deadline := time.Now().Add(5 * time.Second)
	var healthBody []byte
	for {
		resp, err := http.Get(base + "/healthz")
		if err == nil {
			healthBody, _ = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not become healthy: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	var health map[string]any
	if err := json.Unmarshal(healthBody, &health); err != nil || health["status"] != "ok" {
		t.Fatalf("healthz body = %s", string(healthBody))
	}

	// Admin login works with the configured env token.
	resp, err := http.Post(base+"/api/admin/login", "application/json", strings.NewReader(`{"token":"admin-secret"}`))
	if err != nil {
		t.Fatalf("login request: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d body=%s", resp.StatusCode, string(body))
	}
	if len(resp.Cookies()) == 0 {
		t.Fatal("login did not set cookies")
	}

	// Admin API requires the session cookie.
	resp, err = http.Get(base + "/api/admin/tools")
	if err != nil {
		t.Fatalf("tools request: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated tools status = %d, want 401", resp.StatusCode)
	}

	// SPA fallback serves the embedded index for client-side routes.
	resp, err = http.Get(base + "/tools/codex")
	if err != nil {
		t.Fatalf("spa request: %v", err)
	}
	spaBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(spaBody), `id="root"`) {
		t.Fatalf("spa fallback status=%d body=%s", resp.StatusCode, string(spaBody))
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned error: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Run did not shut down after context cancellation")
	}
}
