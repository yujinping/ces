package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testEntries() []Entry {
	return []Entry{
		{
			Name:     "handoff",
			Source:   "registry",
			Repo:     "https://github.com/yujinping/handoff.git",
			Ref:      "main",
			Commit:   strings.Repeat("a", 40),
			Path:     "skills/handoff",
			TreeHash: "hash-a",
		},
		{
			Name:     "my-skill",
			Source:   "builtin",
			Path:     "skills/my-skill",
			TreeHash: "hash-b",
		},
	}
}

func TestSkillLockDirRoundTrip(t *testing.T) {
	root := t.TempDir()
	l := &Lock{Version: lockVersion, Skills: testEntries()}
	if err := saveSkillLock(root, l); err != nil {
		t.Fatalf("saveSkillLock: %v", err)
	}
	for _, name := range []string{"handoff", "my-skill"} {
		b, err := os.ReadFile(filepath.Join(root, skillLockDirName, name+".json"))
		if err != nil {
			t.Fatalf("缺文件 %s.json: %v", name, err)
		}
		if !strings.Contains(string(b), `"kind": "skill"`) {
			t.Fatalf("%s.json 缺 kind: %s", name, b)
		}
	}
	got, err := loadSkillLock(root)
	if err != nil {
		t.Fatalf("loadSkillLock: %v", err)
	}
	if len(got.Skills) != 2 || got.Skills[0].Name != "handoff" || got.Skills[1].Name != "my-skill" {
		t.Fatalf("读回不一致: %+v", got.Skills)
	}
	if got.Skills[0].Commit != strings.Repeat("a", 40) || got.Skills[1].Source != "builtin" {
		t.Fatalf("字段丢失: %+v", got.Skills)
	}
}

func TestSkillLockDirMissingIsEmpty(t *testing.T) {
	l, err := loadSkillLock(t.TempDir())
	if err != nil {
		t.Fatalf("不存在的 skills.lock.d 应返回空 lock: %v", err)
	}
	if len(l.Skills) != 0 {
		t.Fatalf("期望空 lock，实际 %d 条", len(l.Skills))
	}
}

func TestSkillLockDirRejectsMismatch(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, skillLockDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"kind":"skill","name":"other","source":"builtin","path":"skills/other","tree_hash":"h"}`
	if err := os.WriteFile(filepath.Join(dir, "mine.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSkillLock(root); err == nil {
		t.Fatal("name 与文件名不一致应报错")
	}
}

func TestSkillLockDirRejectsBadKind(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, skillLockDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"kind":"tool","name":"mine","source":"builtin","path":"skills/mine","tree_hash":"h"}`
	if err := os.WriteFile(filepath.Join(dir, "mine.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSkillLock(root); err == nil {
		t.Fatal("kind 不是 skill 应报错")
	}
}

func TestSaveSkillLockRemovesDeletedEntry(t *testing.T) {
	root := t.TempDir()
	l := &Lock{Version: lockVersion, Skills: testEntries()}
	if err := saveSkillLock(root, l); err != nil {
		t.Fatal(err)
	}
	if !l.remove("handoff") {
		t.Fatal("应移除 handoff")
	}
	if err := saveSkillLock(root, l); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, skillLockDirName, "handoff.json")); !os.IsNotExist(err) {
		t.Fatalf("已移除的条目文件应被删除: %v", err)
	}
	got, err := loadSkillLock(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Skills) != 1 || got.Skills[0].Name != "my-skill" {
		t.Fatalf("剩余 lock 不对: %+v", got.Skills)
	}
}
