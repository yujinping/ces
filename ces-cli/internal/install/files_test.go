package install

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeTempFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func recoveryFiles(t *testing.T, stateDir string) []string {
	t.Helper()
	ents, err := os.ReadDir(filepath.Join(stateDir, "recovery"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	return names
}

func TestTransactionReplaceAndCommit(t *testing.T) {
	dir := t.TempDir()
	stateDir := t.TempDir()
	tx := NewFileTransaction(stateDir)
	target := writeTempFile(t, dir, "tool", "old")
	temp := writeTempFile(t, dir, "tool.new", "new")

	rec, err := tx.Replace(temp, target)
	if err != nil {
		t.Fatalf("Replace() error = %v", err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "new" {
		t.Fatalf("target = %q, want new", got)
	}
	backup, _ := os.ReadFile(rec.Backup)
	if string(backup) != "old" {
		t.Fatalf("backup = %q, want old", backup)
	}
	if n := len(recoveryFiles(t, stateDir)); n != 1 {
		t.Fatalf("recovery records = %d, want 1", n)
	}
	if err := tx.Commit(rec); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
	if _, err := os.Stat(rec.Backup); !os.IsNotExist(err) {
		t.Fatal("backup left behind after commit")
	}
	if n := len(recoveryFiles(t, stateDir)); n != 0 {
		t.Fatalf("recovery records = %d after commit", n)
	}
}

func TestTransactionReplaceFreshFile(t *testing.T) {
	dir := t.TempDir()
	stateDir := t.TempDir()
	tx := NewFileTransaction(stateDir)
	target := filepath.Join(dir, "newtool")
	temp := writeTempFile(t, dir, "tool.new", "fresh")

	rec, err := tx.Replace(temp, target)
	if err != nil {
		t.Fatalf("Replace() error = %v", err)
	}
	if rec.HadOld {
		t.Fatal("HadOld = true for fresh install")
	}
	if err := tx.Commit(rec); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("target missing: %v", err)
	}
}

func TestTransactionRollbackRestoresOld(t *testing.T) {
	dir := t.TempDir()
	stateDir := t.TempDir()
	tx := NewFileTransaction(stateDir)
	target := writeTempFile(t, dir, "tool", "old")
	temp := writeTempFile(t, dir, "tool.new", "new")
	rec, err := tx.Replace(temp, target)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(rec); err != nil {
		t.Fatalf("Rollback() error = %v", err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "old" {
		t.Fatalf("target = %q, want old", got)
	}
	if _, err := os.Stat(rec.Backup); !os.IsNotExist(err) {
		t.Fatal("backup left behind after rollback")
	}
	if n := len(recoveryFiles(t, stateDir)); n != 0 {
		t.Fatalf("recovery records = %d after rollback", n)
	}
}

func TestTransactionSecondRenameFailureRestoresOld(t *testing.T) {
	dir := t.TempDir()
	stateDir := t.TempDir()
	tx := NewFileTransaction(stateDir)
	calls := 0
	realRename := os.Rename
	tx.renameFunc = func(from, to string) error {
		calls++
		if calls == 2 {
			return errors.New("injected rename failure")
		}
		return realRename(from, to)
	}
	target := writeTempFile(t, dir, "tool", "old")
	temp := writeTempFile(t, dir, "tool.new", "new")

	if _, err := tx.Replace(temp, target); err == nil {
		t.Fatal("Replace() succeeded, want injected failure")
	}
	got, _ := os.ReadFile(target)
	if string(got) != "old" {
		t.Fatalf("target = %q, want old after failed replace", got)
	}
	if n := len(recoveryFiles(t, stateDir)); n != 0 {
		t.Fatalf("recovery records = %d after failed replace", n)
	}
	if _, err := os.Stat(temp); !os.IsNotExist(err) {
		t.Fatalf("temp file %s left behind", temp)
	}
}

func TestRecoverPendingRestoresInterruptedSwap(t *testing.T) {
	dir := t.TempDir()
	stateDir := t.TempDir()
	tx := NewFileTransaction(stateDir)
	target := writeTempFile(t, dir, "tool", "old")
	backup := target + ".ces-bak"
	if err := os.Rename(target, backup); err != nil {
		t.Fatal(err)
	}
	temp := writeTempFile(t, dir, "tool.new", "new")
	rec := recoveryRecord{Target: target, Backup: backup, Temp: temp, HadOld: true}
	if err := tx.writeRecord(rec); err != nil {
		t.Fatal(err)
	}
	if err := tx.RecoverPending(); err != nil {
		t.Fatalf("RecoverPending() error = %v", err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "old" {
		t.Fatalf("target = %q, want old", got)
	}
	if _, err := os.Stat(temp); !os.IsNotExist(err) {
		t.Fatal("temp left behind")
	}
	if n := len(recoveryFiles(t, stateDir)); n != 0 {
		t.Fatalf("recovery records = %d", n)
	}
}

func TestRecoverPendingCleansCommittedSwap(t *testing.T) {
	dir := t.TempDir()
	stateDir := t.TempDir()
	tx := NewFileTransaction(stateDir)
	target := writeTempFile(t, dir, "tool", "new")
	backup := writeTempFile(t, dir, "tool.ces-bak", "old")
	rec := recoveryRecord{Target: target, Backup: backup, Temp: filepath.Join(dir, "gone"), HadOld: true}
	if err := tx.writeRecord(rec); err != nil {
		t.Fatal(err)
	}
	if err := tx.RecoverPending(); err != nil {
		t.Fatalf("RecoverPending() error = %v", err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "new" {
		t.Fatalf("target = %q, want new", got)
	}
	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Fatal("backup left behind")
	}
	if n := len(recoveryFiles(t, stateDir)); n != 0 {
		t.Fatalf("recovery records = %d", n)
	}
}
