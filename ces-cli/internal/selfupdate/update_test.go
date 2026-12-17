package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yujinping/ces/ces-cli/internal/install"
	"github.com/yujinping/ces/internal/protocol"
)

type fakeGuard struct {
	kept     int
	restored int
}

func (g *fakeGuard) KeepAcrossExec() error {
	g.kept++
	return nil
}

func (g *fakeGuard) RestoreCloseOnExec() error {
	g.restored++
	return nil
}

type fakeExec struct {
	calls int
	path  string
	argv  []string
	env   []string
	err   error
}

func (f *fakeExec) exec(path string, argv, env []string) error {
	f.calls++
	f.path = path
	f.argv = append([]string(nil), argv...)
	f.env = append([]string(nil), env...)
	return f.err
}

func sha(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func seedBlob(t *testing.T, cache string, payload []byte) protocol.Artifact {
	t.Helper()
	digest := sha(payload)
	dir := filepath.Join(cache, "blobs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, digest), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	return protocol.Artifact{URL: "http://example.com/ces", SHA256: digest, Size: int64(len(payload)), Format: "binary"}
}

func writeOldExe(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	exe := filepath.Join(dir, "ces")
	if err := os.WriteFile(exe, []byte("old-exe"), 0o751); err != nil {
		t.Fatal(err)
	}
	return dir, exe
}

func TestUpdateReplacesExecutableAndKeepsBackup(t *testing.T) {
	_, exe := writeOldExe(t)
	cache := t.TempDir()
	stateDir := t.TempDir()
	payload := []byte("new-exe")
	artifact := seedBlob(t, cache, payload)
	guard := &fakeGuard{}
	fx := &fakeExec{}
	u := &FileUpdater{
		Executable: func() (string, error) { return exe, nil },
		Blobs:      install.NewBlobStore(cache),
		Tx:         install.NewFileTransaction(stateDir),
		Guard:      guard,
		StateID:    "st_1",
		LookupEnv:  func(string) (string, bool) { return "", false },
		ExecFunc:   fx.exec,
	}
	restart, err := u.Update(context.Background(), protocol.ClientUpdate{Version: "0.9.0", Artifact: artifact})
	if err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	got, _ := os.ReadFile(exe)
	if string(got) != "new-exe" {
		t.Fatalf("executable = %q, want new-exe", got)
	}
	info, _ := os.Stat(exe)
	if info.Mode().Perm() != 0o751 {
		t.Fatalf("mode = %o, want 751", info.Mode().Perm())
	}
	bak, err := os.ReadFile(exe + ".ces-bak")
	if err != nil || string(bak) != "old-exe" {
		t.Fatalf("backup = %q, %v; want old-exe", bak, err)
	}
	if err := restart.Exec(context.Background(), []string{"ces", "sync"}, []string{"FOO=bar"}); err != nil {
		t.Fatalf("Exec() error = %v", err)
	}
	wantExe, _ := filepath.EvalSymlinks(exe)
	if fx.calls != 1 || fx.path != wantExe {
		t.Fatalf("exec calls=%d path=%q want %q", fx.calls, fx.path, wantExe)
	}
	if len(fx.argv) != 2 || fx.argv[1] != "sync" {
		t.Fatalf("exec argv = %v", fx.argv)
	}
	if guard.kept != 1 || guard.restored != 0 {
		t.Fatalf("guard kept=%d restored=%d", guard.kept, guard.restored)
	}
	foundFOO, foundMarker := false, false
	for _, kv := range fx.env {
		if kv == "FOO=bar" {
			foundFOO = true
		}
		if kv == MarkerEnvKey+"="+Marker("st_1", "0.9.0") {
			foundMarker = true
		}
	}
	if !foundFOO || !foundMarker {
		t.Fatalf("exec env = %v", fx.env)
	}
}

func TestUpdateExecFailureRollsBackAndRestoresCloseOnExec(t *testing.T) {
	_, exe := writeOldExe(t)
	cache := t.TempDir()
	stateDir := t.TempDir()
	artifact := seedBlob(t, cache, []byte("new-exe"))
	guard := &fakeGuard{}
	fx := &fakeExec{err: errors.New("exec failed")}
	u := &FileUpdater{
		Executable: func() (string, error) { return exe, nil },
		Blobs:      install.NewBlobStore(cache),
		Tx:         install.NewFileTransaction(stateDir),
		Guard:      guard,
		StateID:    "st_1",
		LookupEnv:  func(string) (string, bool) { return "", false },
		ExecFunc:   fx.exec,
	}
	restart, err := u.Update(context.Background(), protocol.ClientUpdate{Version: "0.9.0", Artifact: artifact})
	if err != nil {
		t.Fatal(err)
	}
	if err := restart.Exec(context.Background(), nil, nil); err == nil {
		t.Fatal("Exec() succeeded, want error")
	}
	if guard.kept != 1 || guard.restored != 1 {
		t.Fatalf("guard kept=%d restored=%d", guard.kept, guard.restored)
	}
	got, _ := os.ReadFile(exe)
	if string(got) != "old-exe" {
		t.Fatalf("executable = %q, want restored old-exe", got)
	}
	if _, err := os.Stat(exe + ".ces-bak"); !os.IsNotExist(err) {
		t.Fatal("backup left behind after rollback")
	}
}

func TestUpdateForStateUsesProvidedStateAndGuard(t *testing.T) {
	_, exe := writeOldExe(t)
	cache := t.TempDir()
	artifact := seedBlob(t, cache, []byte("new-exe"))
	guard := &fakeGuard{}
	fx := &fakeExec{}
	u := &FileUpdater{
		Executable: func() (string, error) { return exe, nil },
		Blobs:      install.NewBlobStore(cache),
		Tx:         install.NewFileTransaction(t.TempDir()),
		LookupEnv:  func(string) (string, bool) { return "", false },
		ExecFunc:   fx.exec,
	}
	restart, err := u.UpdateForState(context.Background(), protocol.ClientUpdate{Version: "0.9.0", Artifact: artifact}, "st_42", guard)
	if err != nil {
		t.Fatalf("UpdateForState() error = %v", err)
	}
	if err := restart.Exec(context.Background(), []string{"ces", "sync"}, []string{"FOO=bar"}); err != nil {
		t.Fatalf("Exec() error = %v", err)
	}
	if guard.kept != 1 {
		t.Fatalf("guard kept = %d, want 1", guard.kept)
	}
	foundMarker := false
	for _, kv := range fx.env {
		if kv == MarkerEnvKey+"="+Marker("st_42", "0.9.0") {
			foundMarker = true
		}
	}
	if !foundMarker {
		t.Fatalf("exec env = %v, want marker for st_42", fx.env)
	}
}

func TestUpdateChecksumFailureKeepsExecutable(t *testing.T) {
	_, exe := writeOldExe(t)
	cache := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "tampered")
	}))
	defer srv.Close()
	guard := &fakeGuard{}
	fx := &fakeExec{}
	u := &FileUpdater{
		Executable: func() (string, error) { return exe, nil },
		Blobs:      install.NewBlobStore(cache),
		Tx:         install.NewFileTransaction(t.TempDir()),
		Guard:      guard,
		StateID:    "st_1",
		LookupEnv:  func(string) (string, bool) { return "", false },
		ExecFunc:   fx.exec,
	}
	_, err := u.Update(context.Background(), protocol.ClientUpdate{
		Version:  "0.9.0",
		Artifact: protocol.Artifact{URL: srv.URL, SHA256: sha([]byte("expected")), Size: 8},
	})
	if err == nil {
		t.Fatal("Update() succeeded with bad checksum")
	}
	got, _ := os.ReadFile(exe)
	if string(got) != "old-exe" {
		t.Fatalf("executable modified after bad checksum: %q", got)
	}
	if fx.calls != 0 {
		t.Fatal("exec called after bad checksum")
	}
}

func TestUpdateLoopDetectedByMarker(t *testing.T) {
	_, exe := writeOldExe(t)
	cache := t.TempDir()
	artifact := seedBlob(t, cache, []byte("new-exe"))
	fx := &fakeExec{}
	u := &FileUpdater{
		Executable: func() (string, error) { return exe, nil },
		Blobs:      install.NewBlobStore(cache),
		Tx:         install.NewFileTransaction(t.TempDir()),
		Guard:      &fakeGuard{},
		StateID:    "st_1",
		LookupEnv: func(key string) (string, bool) {
			if key == MarkerEnvKey {
				return Marker("st_1", "0.9.0"), true
			}
			return "", false
		},
		ExecFunc: fx.exec,
	}
	_, err := u.Update(context.Background(), protocol.ClientUpdate{Version: "0.9.0", Artifact: artifact})
	if !errors.Is(err, ErrUpdateLoop) {
		t.Fatalf("Update() = %v, want ErrUpdateLoop", err)
	}
	if fx.calls != 0 {
		t.Fatal("exec called on update loop")
	}
	got, _ := os.ReadFile(exe)
	if string(got) != "old-exe" {
		t.Fatalf("executable modified on loop: %q", got)
	}
}

func TestUpdateLoopIgnoresMarkerForOtherState(t *testing.T) {
	_, exe := writeOldExe(t)
	cache := t.TempDir()
	artifact := seedBlob(t, cache, []byte("new-exe"))
	u := &FileUpdater{
		Executable: func() (string, error) { return exe, nil },
		Blobs:      install.NewBlobStore(cache),
		Tx:         install.NewFileTransaction(t.TempDir()),
		Guard:      &fakeGuard{},
		StateID:    "st_2",
		LookupEnv: func(key string) (string, bool) {
			if key == MarkerEnvKey {
				return Marker("st_1", "0.9.0"), true
			}
			return "", false
		},
		ExecFunc: (&fakeExec{}).exec,
	}
	if _, err := u.Update(context.Background(), protocol.ClientUpdate{Version: "0.9.0", Artifact: artifact}); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
}

func TestParseMarker(t *testing.T) {
	state, version, ok := ParseMarker("st_1:0.9.0")
	if !ok || state != "st_1" || version != "0.9.0" {
		t.Fatalf("ParseMarker() = %q, %q, %v", state, version, ok)
	}
	if _, _, ok := ParseMarker("garbage"); ok {
		t.Fatal("ParseMarker accepted garbage")
	}
	if _, _, ok := ParseMarker(strings.Repeat(":", 2)); ok {
		t.Fatal("ParseMarker accepted empty parts")
	}
}
