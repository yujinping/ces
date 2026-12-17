package main

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestConfigRegistryIndexNormalize(t *testing.T) {
	c := defaultConfig()
	c.Registry.Index = "  https://example.com/skills.json  "
	c.normalize()
	if c.Registry.Index != "https://example.com/skills.json" {
		t.Fatalf("index 未 trim: %q", c.Registry.Index)
	}
	if err := c.validate(); err != nil {
		t.Fatalf("合法 index 被拒绝: %v", err)
	}
}

func TestConfigRegistryIndexScheme(t *testing.T) {
	c := defaultConfig()
	c.Registry.Index = "ftp://example.com/skills.json"
	if err := c.validate(); err == nil {
		t.Fatal("ftp:// 应被拒绝")
	}
	c.Registry.Index = "file:///tmp/skills.json"
	if err := c.validate(); err != nil {
		t.Fatalf("file:// 应被允许: %v", err)
	}
}

func TestConfigRemoteRefDefault(t *testing.T) {
	c := defaultConfig()
	c.Remote.Repo = "https://example.com/skills.git"
	c.Remote.Ref = ""
	c.normalize()
	if c.remoteRef() != "main" {
		t.Fatalf("remote ref 默认值 = %q", c.remoteRef())
	}
	if c.remoteRepo() != "https://example.com/skills.git" {
		t.Fatalf("remote repo = %q", c.remoteRepo())
	}
}

func TestDefaultUserConfigPath(t *testing.T) {
	t.Setenv("CES_CONFIG", "~/custom-ces.toml")
	got := defaultUserConfigPath()
	if got == "" || strings.Contains(got, "~") {
		t.Fatalf("CES_CONFIG 未展开: %q", got)
	}
}

func TestDefaultUserConfigPathDefaultsToCes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CES_CONFIG", "")
	t.Setenv("SKILLS_CONFIG", "~/legacy-skills.toml")
	want := filepath.Join(home, ".config", "ces", "config.toml")
	if got := defaultUserConfigPath(); got != want {
		t.Fatalf("默认配置路径 = %q，想要 %q", got, want)
	}
}

func TestCesCacheDirPrefersCesEnv(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CES_CACHE", dir)
	if got := cesCacheDir(); got != dir {
		t.Fatalf("CES_CACHE 未生效: %q", got)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CES_CACHE", "")
	t.Setenv("SKILLS_CACHE", filepath.Join(home, "legacy"))
	got := cesCacheDir()
	if strings.HasSuffix(filepath.ToSlash(got), "/legacy") || !strings.HasSuffix(filepath.ToSlash(got), "/ces") {
		t.Fatalf("缓存目录 = %q，想要 .../ces 且忽略 SKILLS_CACHE", got)
	}
}

func TestLoadConfigStillReadsSkillsRepoConfig(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "config", "skills")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[install]\ndir = \"/kept\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := loadConfig(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Install.Dir != "/kept" {
		t.Fatalf("config/skills/config.toml 应保持不变: %+v", cfg.Install)
	}
}

func TestLoadConfigIgnoresLegacySkillctlPath(t *testing.T) {
	root := t.TempDir()
	legacy := filepath.Join(root, "config", "skillctl")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "config.toml"), []byte("[install]\ndir = \"/legacy\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := loadConfig(root, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Install.Dir == "/legacy" {
		t.Fatalf("不应再读 config/skillctl/config.toml: %+v", cfg.Install)
	}
}

// fakeRepo 造一个只有 lock 目录的最小仓库根。
func fakeRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, skillLockDirName), 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

// useUserConfig 写一份用户配置并让 CES_CONFIG 指向它。
func useUserConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CES_CONFIG", path)
	return path
}

func TestResolveRootUsesUserConfigRoot(t *testing.T) {
	repo := fakeRepo(t)
	useUserConfig(t, "root = "+strconv.Quote(repo)+"\n")
	t.Chdir(t.TempDir())
	got, err := resolveRoot("", "")
	if err != nil {
		t.Fatalf("resolveRoot: %v", err)
	}
	if got != repo {
		t.Fatalf("root = %q，想要配置里的 %q", got, repo)
	}
}

func TestResolveRootFlagOverridesConfigRoot(t *testing.T) {
	cfgRepo := fakeRepo(t)
	flagRepo := fakeRepo(t)
	useUserConfig(t, "root = "+strconv.Quote(cfgRepo)+"\n")
	got, err := resolveRoot(flagRepo, "")
	if err != nil {
		t.Fatalf("resolveRoot: %v", err)
	}
	if got != flagRepo {
		t.Fatalf("--root 应优先于配置 root，实际 %q", got)
	}
}

func TestResolveRootRejectsInvalidConfigRoot(t *testing.T) {
	bad := t.TempDir()
	cfgPath := useUserConfig(t, "root = "+strconv.Quote(bad)+"\n")
	t.Chdir(t.TempDir())
	_, err := resolveRoot("", "")
	if err == nil {
		t.Fatal("配置 root 指不到仓库时应报错")
	}
	if errors.Is(err, errRootNotFound) {
		t.Fatalf("配置 root 无效不应被当成“未配置”: %v", err)
	}
	if !strings.Contains(err.Error(), cfgPath) {
		t.Fatalf("错误应指出配置文件 %s: %v", cfgPath, err)
	}
}

func TestResolveRootNotFoundFromCwd(t *testing.T) {
	t.Setenv("CES_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
	t.Chdir(t.TempDir())
	_, err := resolveRoot("", "")
	if !errors.Is(err, errRootNotFound) {
		t.Fatalf("cwd 找不到仓库应返回 errRootNotFound，实际 %v", err)
	}
}

func TestExampleConfigsLoad(t *testing.T) {
	user, _, err := loadConfigAt(filepath.Join("examples", "config.toml"))
	if err != nil {
		t.Fatalf("examples/config.toml 不合法: %v", err)
	}
	if user.rootDir() == "" {
		t.Fatal("examples/config.toml 应带 root 样例")
	}
}
