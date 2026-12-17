package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPendingStorePersistsAcrossInstances(t *testing.T) {
	t.Setenv("CES_STATE", t.TempDir())
	store, err := newPendingStore()
	if err != nil {
		t.Fatal(err)
	}
	rec := pendingPublication{
		ID:         "demo",
		Repository: "https://example.com/one.git",
		Ref:        "main",
		BaseCommit: "1111111111111111111111111111111111111111",
		Stage:      pendingApplying,
		Unit:       demoUnit("2.0.0"),
	}
	if err := store.Save(rec); err != nil {
		t.Fatal(err)
	}
	rec.Stage = pendingInstalled
	if err := store.Save(rec); err != nil {
		t.Fatal(err)
	}

	// Simulate another process: nothing is held in memory.
	other, err := newPendingStore()
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := other.Get(rec.Repository, rec.Ref, rec.ID)
	if err != nil || !ok {
		t.Fatalf("读取待发布记录: ok=%v err=%v", ok, err)
	}
	if got.Stage != pendingInstalled || got.Unit.Version != "2.0.0" {
		t.Fatalf("待发布记录不完整: %+v", got)
	}
	list, err := other.List()
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, err=%v", list, err)
	}
}

func TestPendingStoreSeparatesRepositories(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CES_STATE", root)
	store, err := newPendingStore()
	if err != nil {
		t.Fatal(err)
	}
	first := pendingPublication{ID: "demo", Repository: "https://example.com/a.git", Ref: "main", Stage: pendingInstalled, Unit: demoUnit("2.0.0")}
	second := pendingPublication{ID: "demo", Repository: "https://example.com/b.git", Ref: "main", Stage: pendingInstalled, Unit: demoUnit("3.0.0")}
	if err := store.Save(first); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(second); err != nil {
		t.Fatal(err)
	}
	if err := store.Remove(first.Repository, first.Ref, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := store.Get(first.Repository, first.Ref, first.ID); ok {
		t.Fatal("删除一个仓库的记录不应影响另一个仓库")
	}
	got, ok, err := store.Get(second.Repository, second.Ref, second.ID)
	if err != nil || !ok || got.Unit.Version != "3.0.0" {
		t.Fatalf("另一个仓库记录丢失: ok=%v err=%v got=%+v", ok, err, got)
	}
	if entries, _ := os.ReadDir(root); len(entries) == 0 {
		t.Fatalf("状态目录 %s 不应为空", filepath.Clean(root))
	}
}
