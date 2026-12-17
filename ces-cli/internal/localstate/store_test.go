package localstate

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/yujinping/ces/internal/protocol"
)

func TestStateDirPrecedence(t *testing.T) {
	lookup := func(k string) (string, bool) {
		switch k {
		case "CES_STATE":
			return "/tmp/ces-state", true
		case "XDG_STATE_HOME":
			return "/tmp/xdg-state", true
		}
		return "", false
	}
	got, err := StateDir(lookup, "/home/me")
	if err != nil {
		t.Fatal(err)
	}
	if got != "/tmp/ces-state" {
		t.Fatalf("StateDir() = %q, want CES_STATE", got)
	}

	got, err = StateDir(func(k string) (string, bool) {
		if k == "XDG_STATE_HOME" {
			return "/tmp/xdg-state", true
		}
		return "", false
	}, "/home/me")
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join("/tmp/xdg-state", "ces") {
		t.Fatalf("StateDir() = %q, want XDG_STATE_HOME", got)
	}

	got, err = StateDir(func(string) (string, bool) { return "", false }, "/home/me")
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join("/home/me", ".local", "state", "ces") {
		t.Fatalf("StateDir() = %q, want default", got)
	}
}

func TestCacheDirPrecedence(t *testing.T) {
	got, err := CacheDir(func(k string) (string, bool) {
		if k == "CES_CACHE" {
			return "/tmp/ces-cache", true
		}
		return "", false
	}, "/home/me")
	if err != nil || got != "/tmp/ces-cache" {
		t.Fatalf("CacheDir() = %q, %v", got, err)
	}
	got, err = CacheDir(func(k string) (string, bool) {
		if k == "XDG_CACHE_HOME" {
			return "/tmp/xdg-cache", true
		}
		return "", false
	}, "/home/me")
	if err != nil || got != filepath.Join("/tmp/xdg-cache", "ces") {
		t.Fatalf("CacheDir() = %q, %v", got, err)
	}
	got, err = CacheDir(func(string) (string, bool) { return "", false }, "/home/me")
	if err != nil || got != filepath.Join("/home/me", ".cache", "ces") {
		t.Fatalf("CacheDir() = %q, %v", got, err)
	}
}

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestReadInstallIDMissingDoesNotCreateDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state-not-there")
	s := Store{Dir: dir}
	id, ok, err := s.ReadInstallID()
	if err != nil {
		t.Fatalf("ReadInstallID() error = %v", err)
	}
	if ok || id != "" {
		t.Fatalf("ReadInstallID() = %q, %v", id, ok)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("ReadInstallID created state dir")
	}
}

func TestEnsureInstallID(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	s := Store{Dir: dir}
	id, err := s.EnsureInstallID(rand.Reader)
	if err != nil {
		t.Fatalf("EnsureInstallID() error = %v", err)
	}
	if !uuidRe.MatchString(id) {
		t.Fatalf("install id %q is not a v4 UUID", id)
	}
	got, ok, err := s.ReadInstallID()
	if err != nil || !ok || got != id {
		t.Fatalf("ReadInstallID() = %q, %v, %v", got, ok, err)
	}
	again, err := s.EnsureInstallID(rand.Reader)
	if err != nil || again != id {
		t.Fatalf("EnsureInstallID() second = %q, %v", again, err)
	}
}

func TestEnsureInstallIDConcurrent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	const n = 8
	ids := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			s := Store{Dir: dir}
			r := bytes.NewReader(bytes.Repeat([]byte{byte(i + 1)}, 16))
			ids[i], errs[i] = s.EnsureInstallID(r)
		}(i)
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("goroutine %d error = %v", i, errs[i])
		}
		if ids[i] != ids[0] {
			t.Fatalf("goroutine %d got %q, want %q", i, ids[i], ids[0])
		}
	}
}

func TestReadInstallIDRejectsInvalid(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	if err := os.WriteFile(filepath.Join(dir, "install_id"), []byte("not-a-uuid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ReadInstallID(); !errors.Is(err, ErrInvalidInstallID) {
		t.Fatalf("ReadInstallID() = %v, want ErrInvalidInstallID", err)
	}
	if _, err := s.EnsureInstallID(rand.Reader); !errors.Is(err, ErrInvalidInstallID) {
		t.Fatalf("EnsureInstallID() = %v, want ErrInvalidInstallID", err)
	}
	// Invalid existing id must not be silently replaced.
	data, _ := os.ReadFile(filepath.Join(dir, "install_id"))
	if string(data) != "not-a-uuid\n" {
		t.Fatalf("install_id was modified: %q", data)
	}
}

func TestWriteSummaryRoundTripAndBadSummary(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "state")}
	good := Summary{
		StateID:   "st_1",
		Results:   []protocol.SyncResult{{Surface: "tool", Kind: "tool", ID: "codex", Action: "installed", Status: "ok"}},
		Inventory: []protocol.InventoryItem{{Kind: "tool", ID: "codex", Version: "1.0.0", Path: "/bin/codex", Managed: true}},
		UpdatedAt: time.Unix(1000, 0).UTC(),
	}
	if err := s.WriteSummary(good); err != nil {
		t.Fatalf("WriteSummary() error = %v", err)
	}
	got, ok, err := s.ReadSummary()
	if err != nil || !ok {
		t.Fatalf("ReadSummary() = %+v, %v, %v", got, ok, err)
	}
	if got.StateID != "st_1" || len(got.Results) != 1 || len(got.Inventory) != 1 {
		t.Fatalf("ReadSummary() = %+v", got)
	}

	bad := good
	bad.StateID = ""
	if err := s.WriteSummary(bad); err == nil {
		t.Fatal("WriteSummary(bad) succeeded")
	}
	got, ok, err = s.ReadSummary()
	if err != nil || !ok || got.StateID != "st_1" {
		t.Fatalf("bad summary overwrote good one: %+v, %v, %v", got, ok, err)
	}
}

func TestReadSummaryCorrupt(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(s.Dir, "summary.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ReadSummary(); err == nil {
		t.Fatal("ReadSummary() succeeded on corrupt json")
	}
	// Corrupt file must stay in place for inspection.
	if _, err := os.Stat(filepath.Join(s.Dir, "summary.json")); err != nil {
		t.Fatalf("corrupt summary removed: %v", err)
	}
}

func TestManifestRoundTrip(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "state")}
	m, err := s.ReadManifest()
	if err != nil || len(m.Entries) != 0 {
		t.Fatalf("ReadManifest() = %+v, %v", m, err)
	}
	m.Entries = []ManifestEntry{{
		Kind: "tool", ID: "codex", Version: "1.0.0", Driver: "release",
		CommandPath: "/tmp/codex", Files: []string{"/tmp/codex"},
		InstalledAt: time.Unix(2000, 0).UTC(),
	}}
	if err := s.WriteManifest(m); err != nil {
		t.Fatalf("WriteManifest() error = %v", err)
	}
	got, err := s.ReadManifest()
	if err != nil || len(got.Entries) != 1 || got.Entries[0].ID != "codex" {
		t.Fatalf("ReadManifest() = %+v, %v", got, err)
	}
	// Atomic write leaves no temp files behind.
	ents, _ := os.ReadDir(s.Dir)
	for _, e := range ents {
		if e.Name() != "manifest.json" {
			t.Fatalf("unexpected state file %q", e.Name())
		}
	}
}

func TestSummaryIsValidJSON(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	sm := Summary{StateID: "st", UpdatedAt: time.Now().UTC()}
	if err := s.WriteSummary(sm); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, "summary.json"))
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("summary is not valid json: %v", err)
	}
}
