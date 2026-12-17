package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitWritesUserConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.toml")
	out := captureStdout(t, func() {
		if code := cmdInit([]string{
			"--config", path,
			"--repo", "https://example.com/s.git",
			"--ref", "dev",
			"--dir", "~/skills",
			"--machine", "m1",
			"--json",
		}); code != 0 {
			t.Fatalf("init 退出码 %d", code)
		}
	})
	var resp struct {
		Path       string `json:"path"`
		Repository string `json:"repository"`
		Ref        string `json:"ref"`
		Machine    string `json:"machine"`
		InstallDir string `json:"install_dir"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("init --json 输出不合法: %v\n%s", err, out)
	}
	if resp.Path != path || resp.Repository != "https://example.com/s.git" || resp.Ref != "dev" || resp.Machine != "m1" {
		t.Fatalf("init --json 字段不对: %+v", resp)
	}
	cfg, _, err := loadConfigAt(path)
	if err != nil {
		t.Fatalf("init 写的配置读不回来: %v", err)
	}
	if cfg.Repository.Repo != "https://example.com/s.git" || cfg.Repository.Ref != "dev" {
		t.Fatalf("repository 不对: %+v", cfg.Repository)
	}
	if cfg.Machine.Name != "m1" {
		t.Fatalf("machine 不对: %q", cfg.Machine.Name)
	}
	if cfg.Install.Dir != "~/skills" {
		t.Fatalf("安装目录不对: %+v", cfg.Install)
	}
}

func TestInitRefusesOverwriteWithoutForce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	original := "# keep me\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := cmdInit([]string{"--config", path, "--repo", "https://example.com/new.git"}); code != 2 {
		t.Fatalf("已存在且无 --force 应退出 2，实际 %d", code)
	}
	got, _ := os.ReadFile(path)
	if string(got) != original {
		t.Fatalf("拒绝覆盖时文件被改动: %q", got)
	}
	if code := cmdInit([]string{"--config", path, "--repo", "https://example.com/new.git", "--force"}); code != 0 {
		t.Fatalf("--force 应成功，实际 %d", code)
	}
	cfg, _, err := loadConfigAt(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Repository.Repo != "https://example.com/new.git" {
		t.Fatalf("--force 后 repository 不对: %q", cfg.Repository.Repo)
	}
}

func TestInitDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	out := captureStdout(t, func() {
		if code := cmdInit([]string{"--config", path, "--repo", "https://example.com/s.git"}); code != 0 {
			t.Fatalf("init 退出码 %d", code)
		}
	})
	if strings.TrimSpace(out) == "" {
		t.Fatal("init 应打印写入路径")
	}
	cfg, _, err := loadConfigAt(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Repository.Ref != "main" {
		t.Fatalf("ref 默认应为 main，实际 %q", cfg.Remote.Ref)
	}
	if strings.TrimSpace(cfg.Machine.Name) == "" {
		t.Fatal("machine 应有默认主机名")
	}
}

func TestInitWithoutRepoStillValid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if code := cmdInit([]string{"--config", path, "--machine", "solo"}); code != 0 {
		t.Fatalf("init 退出码 %d", code)
	}
	cfg, _, err := loadConfigAt(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Machine.Name != "solo" || cfg.Repository.Repo != "" {
		t.Fatalf("配置不对: %+v", cfg)
	}
}

func TestInitWritesRoot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	out := captureStdout(t, func() {
		if code := cmdInit([]string{"--config", path, "--root", "~/workspace/agents-skills", "--json"}); code != 0 {
			t.Fatalf("init 退出码 %d", code)
		}
	})
	var resp struct {
		Root string `json:"workspace_root"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("init --json 输出不合法: %v\n%s", err, out)
	}
	if resp.Root != "~/workspace/agents-skills" {
		t.Fatalf("init --json root = %q", resp.Root)
	}
	cfg, _, err := loadConfigAt(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Workspace.Root != "~/workspace/agents-skills" {
		t.Fatalf("workspace.root 未写入配置: %q", cfg.Workspace.Root)
	}
}
