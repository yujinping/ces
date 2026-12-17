package scheduler

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yujinping/ces/ces-server/internal/auth"
	"github.com/yujinping/ces/ces-server/internal/catalog"
	"github.com/yujinping/ces/internal/protocol"
	"github.com/yujinping/ces/ces-server/internal/store"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "ces.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func addTool(t *testing.T, st *store.Store, name, sourceType string) {
	t.Helper()
	_, err := st.CreateTool(context.Background(), store.CreateToolInput{
		Name: name, Driver: "release",
		Source:  catalog.Source{Type: sourceType, Repo: "owner/" + name, URL: "https://example.com/" + name},
		Install: catalog.InstallDesc{Driver: "release", Command: name, Dir: "/usr/local/bin"},
		Track:   "latest", Channel: "stable", Enabled: true, Targets: store.ToolTargets{Mode: "all"},
		Version: store.ToolVersionInput{Version: "1.0.0", Status: "ready", Assets: []store.AssetInput{{OS: "darwin", Arch: "arm64", URL: "https://example.com/a.tar.gz", SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}}},
		SetDesired: true,
	}, "admin")
	if err != nil {
		t.Fatalf("create tool: %v", err)
	}
}

type countingChecker struct {
	count atomic.Int64
	mu    sync.Mutex
	ids   []string
}

func (c *countingChecker) CheckTool(_ context.Context, id string) error {
	c.count.Add(1)
	c.mu.Lock()
	c.ids = append(c.ids, id)
	c.mu.Unlock()
	return nil
}

func (c *countingChecker) checked(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, got := range c.ids {
		if got == id {
			return true
		}
	}
	return false
}

func TestServiceDoesNotRunSameToolConcurrently(t *testing.T) {
	st := openStore(t)
	addTool(t, st, "codex", "github_release")
	started := make(chan struct{})
	release := make(chan struct{})
	checker := &blockingChecker{started: started, release: release}
	svc := NewService(st, checker)

	done := make(chan error, 1)
	go func() { done <- svc.CheckTool(context.Background(), "codex") }()
	<-started

	if err := svc.CheckTool(context.Background(), "codex"); !errors.Is(err, ErrBusy) {
		t.Fatalf("second CheckTool err = %v, want ErrBusy", err)
	}
	if got := checker.count.Load(); got != 1 {
		t.Fatalf("checker ran %d times, want 1", got)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first check: %v", err)
	}
	svc.Wait()
}

type blockingChecker struct {
	started chan struct{}
	release chan struct{}
	count   atomic.Int64
	once    sync.Once
}

func (c *blockingChecker) CheckTool(_ context.Context, _ string) error {
	c.count.Add(1)
	c.once.Do(func() { close(c.started) })
	<-c.release
	return nil
}

func TestSchedulerRunsChecksPeriodically(t *testing.T) {
	st := openStore(t)
	addTool(t, st, "codex", "github_release")
	checker := &countingChecker{}
	svc := NewService(st, checker)
	sched := &Scheduler{Interval: 5 * time.Millisecond, Service: svc}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- sched.Run(ctx) }()

	deadline := time.Now().Add(2 * time.Second)
	for checker.count.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if checker.count.Load() < 2 {
		t.Fatalf("checker ran %d times, want >= 2", checker.count.Load())
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("scheduler did not stop")
	}
}

func TestSchedulerWaitsForInflightOnStop(t *testing.T) {
	st := openStore(t)
	addTool(t, st, "codex", "github_release")
	started := make(chan struct{})
	release := make(chan struct{})
	checker := &blockingChecker{started: started, release: release}
	svc := NewService(st, checker)
	sched := &Scheduler{Interval: 5 * time.Millisecond, Service: svc}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- sched.Run(ctx) }()
	<-started
	cancel()
	select {
	case <-done:
		t.Fatal("scheduler returned before in-flight check finished")
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("scheduler did not stop after in-flight check finished")
	}
}

func TestCheckDueSkipsDirectTools(t *testing.T) {
	st := openStore(t)
	addTool(t, st, "directtool", "direct")
	addTool(t, st, "codex", "github_release")
	checker := &countingChecker{}
	svc := NewService(st, checker)
	svc.CheckDue(context.Background())
	svc.Wait()
	if checker.checked("directtool") {
		t.Fatal("direct source tool must not be checked upstream")
	}
	if !checker.checked("codex") {
		t.Fatal("github tool should be checked")
	}
	if !checker.checked("client:ces") {
		t.Fatal("built-in client channel should be checked")
	}
}

func TestServiceScanTimeouts(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	plain, hash, prefix := auth.NewDeviceToken()
	if _, err := st.CreateDeviceToken(ctx, store.DeviceTokenInput{ID: "tok", Hash: hash, Prefix: prefix, Name: "mbp"}, "admin"); err != nil {
		t.Fatalf("token: %v", err)
	}
	tok, _ := st.AuthenticateDeviceToken(ctx, auth.HashToken(plain))
	m, err := st.ResolveMachineForSync(ctx, tok.ID, protocol.MachineInfo{InstallID: "i1", Name: "mbp", OS: "darwin", Arch: "arm64"})
	if err != nil {
		t.Fatalf("machine: %v", err)
	}
	stateID := store.NewStateID()
	if _, err := st.CreateDesiredState(ctx, stateID, m.ID, []byte(`{}`), nil); err != nil {
		t.Fatalf("state: %v", err)
	}
	svc := NewService(st, &countingChecker{})
	svc.Now = func() time.Time { return time.Now().UTC().Add(2 * time.Hour) }
	n, err := svc.ScanTimeouts(ctx, 30*time.Minute)
	if err != nil || n != 1 {
		t.Fatalf("scan timeouts n=%d err=%v", n, err)
	}
	run, ok, _ := st.LatestSyncRun(ctx, m.ID)
	if !ok || run.Status != "timeout" {
		t.Fatalf("run = %+v", run)
	}
}
