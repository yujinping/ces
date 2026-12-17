package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeCollectionOrigin(t *testing.T) (origin, seed string) {
	t.Helper()
	base := t.TempDir()
	origin = filepath.Join(base, "origin.git")
	mustGit(t, base, "init", "--bare", "-b", "main", origin)
	seed = filepath.Join(base, "seed")
	mustGit(t, base, "init", "-b", "main", seed)
	if err := os.MkdirAll(filepath.Join(seed, toolsDirName), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seed, "root.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := saveUnit(seed, demoUnit("1.0.0")); err != nil {
		t.Fatal(err)
	}
	mustGit(t, seed, "add", "-A")
	mustGit(t, seed, "commit", "-q", "-m", "initial")
	mustGit(t, seed, "remote", "add", "origin", origin)
	mustGit(t, seed, "push", "-q", "-u", "origin", "main")
	mustGit(t, origin, "symbolic-ref", "HEAD", "refs/heads/main")
	return origin, seed
}

func TestRepositorySnapshotClonesThenFetches(t *testing.T) {
	t.Setenv("CES_CACHE", t.TempDir())
	origin, seed := makeCollectionOrigin(t)
	m, err := newRepositoryManager()
	if err != nil {
		t.Fatal(err)
	}
	target := repositoryTarget{Repo: origin, Ref: "main"}
	snap, err := m.Snapshot(target)
	if err != nil {
		t.Fatal(err)
	}
	body, ok, err := snap.ReadFile(toolLockRelPath("demo"))
	if err != nil || !ok || !strings.Contains(string(body), `"version": "1.0.0"`) {
		t.Fatalf("首次快照未读到锁: ok=%v err=%v body=%s", ok, err, body)
	}

	if err := os.WriteFile(filepath.Join(seed, "root.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, seed, "add", "root.txt")
	mustGit(t, seed, "commit", "-q", "-m", "advance")
	mustGit(t, seed, "push", "-q", "origin", "main")

	next, err := m.Snapshot(target)
	if err != nil {
		t.Fatal(err)
	}
	if next.Commit() == snap.Commit() {
		t.Fatal("第二次快照应 fetch 到新 commit")
	}
	body, ok, err = next.ReadFile("root.txt")
	if err != nil || !ok || string(body) != "two\n" {
		t.Fatalf("第二次快照内容不对: ok=%v err=%v body=%q", ok, err, body)
	}
}

func TestRepositoryPublishFileCreatesCommitOnLatestBranch(t *testing.T) {
	t.Setenv("CES_CACHE", t.TempDir())
	origin, seed := makeCollectionOrigin(t)
	m, err := newRepositoryManager()
	if err != nil {
		t.Fatal(err)
	}
	target := repositoryTarget{Repo: origin, Ref: "main"}
	snap, err := m.Snapshot(target)
	if err != nil {
		t.Fatal(err)
	}
	base, ok, err := snap.ReadFile("root.txt")
	if err != nil || !ok {
		t.Fatalf("读基线: ok=%v err=%v", ok, err)
	}

	if err := os.WriteFile(filepath.Join(seed, "other.txt"), []byte("remote-change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, seed, "add", "other.txt")
	mustGit(t, seed, "commit", "-q", "-m", "unrelated")
	mustGit(t, seed, "push", "-q", "origin", "main")

	already, err := m.PublishFile(target, snap.Commit(), "root.txt", []byte("next\n"), func(got []byte) bool {
		return string(got) == "next\n"
	}, "update root")
	if err != nil || already {
		t.Fatalf("发布失败: already=%v err=%v", already, err)
	}
	got := mustGit(t, origin, "show", "main:root.txt")
	if strings.TrimSpace(got) != "next" {
		t.Fatalf("远端内容 = %q", got)
	}
	if !strings.Contains(mustGit(t, origin, "log", "-1", "--format=%s", "main"), "update root") {
		t.Fatalf("缺少发布提交: %s", mustGit(t, origin, "log", "-2", "--oneline", "main"))
	}
	if base == nil {
		t.Fatal("基线内容不应为空")
	}
}

func TestRepositoryPublishRejectsSameFileConflict(t *testing.T) {
	t.Setenv("CES_CACHE", t.TempDir())
	origin, seed := makeCollectionOrigin(t)
	m, err := newRepositoryManager()
	if err != nil {
		t.Fatal(err)
	}
	target := repositoryTarget{Repo: origin, Ref: "main"}
	snap, err := m.Snapshot(target)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(seed, "root.txt"), []byte("other-machine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, seed, "add", "root.txt")
	mustGit(t, seed, "commit", "-q", "-m", "same file")
	mustGit(t, seed, "push", "-q", "origin", "main")
	remoteBefore := strings.TrimSpace(mustGit(t, origin, "rev-parse", "main"))

	_, err = m.PublishFile(target, snap.Commit(), "root.txt", []byte("ours\n"), nil, "ours")
	if !errors.Is(err, errRepositoryConflict) {
		t.Fatalf("同文件并发修改应返回冲突，实际 %v", err)
	}
	if got := strings.TrimSpace(mustGit(t, origin, "rev-parse", "main")); got != remoteBefore {
		t.Fatalf("冲突不能改远端: before=%s after=%s", remoteBefore, got)
	}
}

func TestRepositoryWritableRejectsTag(t *testing.T) {
	t.Setenv("CES_CACHE", t.TempDir())
	origin, seed := makeCollectionOrigin(t)
	mustGit(t, seed, "tag", "v1.0.0")
	mustGit(t, seed, "push", "-q", "origin", "v1.0.0")
	m, err := newRepositoryManager()
	if err != nil {
		t.Fatal(err)
	}
	if err := m.ValidateWritable(repositoryTarget{Repo: origin, Ref: "v1.0.0"}); err == nil {
		t.Fatal("tag 不应被接受为可写 ref")
	}
	if err := m.ValidateWritable(repositoryTarget{Repo: origin, Ref: "main"}); err != nil {
		t.Fatalf("分支应可写: %v", err)
	}
}

func TestRepositoryTargetUsesConfiguredRepositoryOnly(t *testing.T) {
	cfg := defaultConfig()
	cfg.Workspace.Root = "~/work/local"
	cfg.Repository = repositoryConfig{Repo: "https://example.com/collection.git", Ref: "trunk"}
	target, err := repositoryTargetFor(cfg, "", "", "/tmp/user.toml")
	if err != nil {
		t.Fatal(err)
	}
	if target.Repo != cfg.Repository.Repo || target.Ref != "trunk" {
		t.Fatalf("target = %+v", target)
	}
	override, err := repositoryTargetFor(cfg, "file:///tmp/other.git", "dev", "/tmp/user.toml")
	if err != nil || override.Repo != "file:///tmp/other.git" || override.Ref != "dev" {
		t.Fatalf("命令行覆盖失败: %+v %v", override, err)
	}
}

func TestRepositoryTargetDoesNotUseWorkspaceAsFallback(t *testing.T) {
	cfg := defaultConfig()
	cfg.Workspace.Root = "~/work/local"
	if _, err := repositoryTargetFor(cfg, "", "", "/tmp/user.toml"); err == nil || !strings.Contains(err.Error(), "[repository].repo") {
		t.Fatalf("缺 repository 时不能回退 workspace，实际 %v", err)
	}
}

func TestRepositorySnapshotLoadsRepositoryConfig(t *testing.T) {
	t.Setenv("CES_CACHE", t.TempDir())
	origin, seed := makeCollectionOrigin(t)
	if err := os.MkdirAll(filepath.Join(seed, filepath.Dir(configRelPath)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seed, configRelPath), []byte("[tools]\nautopush = false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, seed, "add", configRelPath)
	mustGit(t, seed, "commit", "-q", "-m", "config")
	mustGit(t, seed, "push", "-q", "origin", "main")
	m, err := newRepositoryManager()
	if err != nil {
		t.Fatal(err)
	}
	snap, err := m.Snapshot(repositoryTarget{Repo: origin, Ref: "main"})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := snap.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.toolAutopush() {
		t.Fatal("集合仓库配置的 legacy autopush=false 未读入")
	}
}
