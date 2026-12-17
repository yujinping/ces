//go:build unix

package localstate

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestAcquireLockExclusive(t *testing.T) {
	dir := t.TempDir()
	before, _ := os.ReadDir(dir)

	g1, err := Acquire(dir)
	if err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}
	if _, err := Acquire(dir); !errors.Is(err, ErrSyncBusy) {
		t.Fatalf("second Acquire() = %v, want ErrSyncBusy", err)
	}

	after, _ := os.ReadDir(dir)
	if len(before) != len(after) {
		t.Fatalf("lock created files: before=%d after=%d", len(before), len(after))
	}
	if err := g1.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	g2, err := Acquire(dir)
	if err != nil {
		t.Fatalf("Acquire() after release = %v", err)
	}
	if err := g2.Close(); err != nil {
		t.Fatal(err)
	}
	after, _ = os.ReadDir(dir)
	if len(after) != 0 {
		t.Fatalf("lock left files: %v", after)
	}
}

func TestAcquireLockMissingDirFails(t *testing.T) {
	if _, err := Acquire(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("Acquire() on missing dir succeeded")
	}
}

func TestLockCloseOnExecLifecycle(t *testing.T) {
	dir := t.TempDir()
	g, err := Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	ug, ok := g.(*unixGuard)
	if !ok {
		t.Fatalf("guard type %T", g)
	}
	fd := int(ug.f.Fd())
	flags, err := fcntlGetFD(fd)
	if err != nil {
		t.Fatal(err)
	}
	if flags&syscall.FD_CLOEXEC == 0 {
		t.Fatal("lock fd is not close-on-exec by default")
	}
	if err := g.KeepAcrossExec(); err != nil {
		t.Fatal(err)
	}
	flags, _ = fcntlGetFD(fd)
	if flags&syscall.FD_CLOEXEC != 0 {
		t.Fatal("KeepAcrossExec did not clear FD_CLOEXEC")
	}
	if err := g.RestoreCloseOnExec(); err != nil {
		t.Fatal(err)
	}
	flags, _ = fcntlGetFD(fd)
	if flags&syscall.FD_CLOEXEC == 0 {
		t.Fatal("RestoreCloseOnExec did not restore FD_CLOEXEC")
	}
}
