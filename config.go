package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// configRelPath 是技能仓库内约定的配置文件位置。
const configRelPath = "config/skills/config.toml"

// config 是仓库配置或用户配置的公共结构。
type config struct {
	// Root 是仓库根目录（等同 --root），通常只写在用户配置 ~/.config/ces/config.toml。
	Root     string         `toml:"root"`
	Machine  machineConfig  `toml:"machine"`
	Install  installConfig  `toml:"install"`
	Registry registryConfig `toml:"registry"`
	Remote   remoteConfig   `toml:"remote"`
	Tools    toolsConfig    `toml:"tools"`
}

// machineConfig 是机器标识：tools 的 machines 过滤与 updated_by 用。
type machineConfig struct {
	Name string `toml:"name"`
}

// toolsConfig 是 CLI 工具同步的配置（见 docs/spec-tools.md §7）。
type toolsConfig struct {
	Dir        string `toml:"dir"`
	Autopush   *bool  `toml:"autopush"`
	GithubAPI  string `toml:"github_api"`
	Mirror     string `toml:"mirror"`
	SelfUpdate string `toml:"self_update"`
}

type installConfig struct {
	// Dir 是技能安装根目录，支持 ~ 前缀。
	Dir string `toml:"dir"`
}

type registryConfig struct {
	// Index 是技能集合站索引地址：http(s)://、file:// 或本地路径；为空表示不使用。
	Index string `toml:"index"`
}

type remoteConfig struct {
	// Repo 是技能仓库的 git 地址；消费端 sync 用它拉 lock 和 builtin 技能。
	Repo string `toml:"repo"`
	// Ref 是远端分支 / tag / commit，默认 main。
	Ref string `toml:"ref"`
}

func defaultConfig() config {
	return config{
		Install: installConfig{Dir: "~/.agents/skills"},
		Remote:  remoteConfig{Ref: "main"},
		Tools:   toolsConfig{Dir: "~/.local/bin", GithubAPI: "https://api.github.com", SelfUpdate: "off"},
	}
}

// loadConfig 读取 <root>/config/skills/config.toml；文件不存在时返回默认配置。
func loadConfig(root, path string) (config, string, error) {
	if path == "" {
		path = filepath.Join(root, configRelPath)
	}
	return loadConfigAt(path)
}

// loadUserConfig 读取消费端配置：--config / CES_CONFIG / ~/.config/ces/config.toml。
func loadUserConfig(path string) (config, string, error) {
	if path == "" {
		path = defaultUserConfigPath()
	}
	return loadConfigAt(path)
}

func defaultUserConfigPath() string {
	if env := strings.TrimSpace(os.Getenv("CES_CONFIG")); env != "" {
		return expandHome(env)
	}
	return expandHome("~/.config/ces/config.toml")
}

func loadConfigAt(path string) (config, string, error) {
	path = expandHome(path)
	cfg := defaultConfig()
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, path, nil
		}
		return cfg, path, fmt.Errorf("读取配置 %s 失败: %w", path, err)
	}
	if _, err := toml.Decode(string(b), &cfg); err != nil {
		return cfg, path, fmt.Errorf("解析配置 %s 失败: %w", path, err)
	}
	cfg.normalize()
	if err := cfg.validate(); err != nil {
		return cfg, path, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, path, nil
}

func (c *config) normalize() {
	c.Root = strings.TrimSpace(c.Root)
	c.Install.Dir = strings.TrimSpace(c.Install.Dir)
	if c.Install.Dir == "" {
		c.Install.Dir = "~/.agents/skills"
	}
	c.Registry.Index = strings.TrimSpace(c.Registry.Index)
	c.Remote.Repo = strings.TrimSpace(c.Remote.Repo)
	c.Remote.Ref = strings.TrimSpace(c.Remote.Ref)
	if c.Remote.Repo != "" && c.Remote.Ref == "" {
		c.Remote.Ref = "main"
	}
	c.Machine.Name = strings.TrimSpace(c.Machine.Name)
	c.Tools.Dir = strings.TrimSpace(c.Tools.Dir)
	if c.Tools.Dir == "" {
		c.Tools.Dir = "~/.local/bin"
	}
	c.Tools.GithubAPI = strings.TrimSpace(c.Tools.GithubAPI)
	if c.Tools.GithubAPI == "" {
		c.Tools.GithubAPI = "https://api.github.com"
	}
	c.Tools.Mirror = strings.TrimRight(strings.TrimSpace(c.Tools.Mirror), "/")
	c.Tools.SelfUpdate = strings.TrimSpace(c.Tools.SelfUpdate)
	if c.Tools.SelfUpdate == "" {
		c.Tools.SelfUpdate = "off"
	}
}

// rootDir 返回配置里的仓库根目录（支持 ~ 前缀）；为空表示未配置。
func (c config) rootDir() string {
	return expandHome(strings.TrimSpace(c.Root))
}

// errRootNotFound 表示既没有 --root / 配置 root，从当前目录向上也没找到仓库。
var errRootNotFound = errors.New("未找到仓库根")

// resolveRoot 决定仓库根：--root 显式指定 > 用户配置 root > 从当前目录向上查找。
// cfgPath 是 --config 的值；为空时读 CES_CONFIG / ~/.config/ces/config.toml。
// 找不到（且没配置过）时返回 errRootNotFound，调用方可据此决定是否走远端模式。
func resolveRoot(rootFlag, cfgPath string) (string, error) {
	if v := strings.TrimSpace(rootFlag); v != "" {
		root, rerr := findRoot(expandHome(v))
		if rerr != nil {
			return "", fmt.Errorf("--root %s: %w", v, rerr)
		}
		return root, nil
	}
	cfg, cfgUsed, err := loadUserConfig(cfgPath)
	if err != nil {
		return "", err
	}
	if root := cfg.rootDir(); root != "" {
		r, rerr := findRoot(root)
		if rerr != nil {
			return "", fmt.Errorf("配置 %s 的 root = %q 不是有效的仓库根: %w", cfgUsed, cfg.Root, rerr)
		}
		return r, nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	root, err := findRoot(wd)
	if err != nil {
		return "", fmt.Errorf("%w：向上查找 %s / %s 失败；可在 %s 写 root，或用 --root 指定",
			errRootNotFound, skillLockDirName, toolsDirName, defaultUserConfigPath())
	}
	return root, nil
}

func (c *config) validate() error {
	switch c.Tools.SelfUpdate {
	case "off", "daily", "always":
	default:
		return fmt.Errorf("tools.self_update 只支持 off / daily / always，实际 %q", c.Tools.SelfUpdate)
	}
	if c.Tools.GithubAPI != "" && !strings.HasPrefix(c.Tools.GithubAPI, "http://") && !strings.HasPrefix(c.Tools.GithubAPI, "https://") {
		return fmt.Errorf("tools.github_api 只支持 http(s)://，实际 %q", c.Tools.GithubAPI)
	}
	if c.Registry.Index != "" {
		u := c.Registry.Index
		if strings.Contains(u, "://") &&
			!strings.HasPrefix(u, "http://") &&
			!strings.HasPrefix(u, "https://") &&
			!strings.HasPrefix(u, "file://") {
			return fmt.Errorf("registry.index 只支持 http(s)://、file:// 或本地路径，实际 %q", u)
		}
	}
	return nil
}

// expandHome 展开 ~ 前缀；不改变其他路径。
func expandHome(path string) string {
	if path == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return path
	}
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[2:])
		}
	}
	return path
}

func (c config) installDir() string {
	return expandHome(c.Install.Dir)
}

// toolsDir 返回 CLI 工具的默认安装目录（支持 ~ 前缀）。
func (c config) toolsDir() string {
	return expandHome(c.Tools.Dir)
}

// cesCacheDir 是本地缓存根目录：CES_CACHE 优先，否则 os.UserCacheDir()/ces。
func cesCacheDir() string {
	if env := strings.TrimSpace(os.Getenv("CES_CACHE")); env != "" {
		return env
	}
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, "ces")
}

// toolAutopush：upgrade 成功后是否自动 commit+push，默认开。
func (c config) toolAutopush() bool {
	return c.Tools.Autopush == nil || *c.Tools.Autopush
}

// ghAPI 返回 GitHub API 根地址；CES_GH_API 优先（测试用）。
func (c config) ghAPI() string {
	if env := strings.TrimSpace(os.Getenv("CES_GH_API")); env != "" {
		return strings.TrimRight(env, "/")
	}
	return strings.TrimRight(c.Tools.GithubAPI, "/")
}

// ghMirror 返回下载镜像前缀；CES_GH_MIRROR 优先（测试用）。
func (c config) ghMirror() string {
	if env := strings.TrimSpace(os.Getenv("CES_GH_MIRROR")); env != "" {
		return strings.TrimRight(env, "/")
	}
	return c.Tools.Mirror
}

// ghWeb 返回 github.com 网页根地址（releases/latest 跳转用）；CES_GH_WEB 优先（测试用）。
func (c config) ghWeb() string {
	if env := strings.TrimSpace(os.Getenv("CES_GH_WEB")); env != "" {
		return strings.TrimRight(env, "/")
	}
	return "https://github.com"
}

// machineName 返回机器名；未配置时用主机名。
func (c config) machineName() string {
	if c.Machine.Name != "" {
		return c.Machine.Name
	}
	if h, err := os.Hostname(); err == nil {
		return h
	}
	return "unknown"
}

// registryIndex 返回集合站索引地址；为空表示未配置。
func (c config) registryIndex() string {
	return strings.TrimSpace(c.Registry.Index)
}

func (c config) remoteRepo() string {
	return strings.TrimSpace(c.Remote.Repo)
}

func (c config) remoteRef() string {
	if c.Remote.Ref == "" {
		return "main"
	}
	return c.Remote.Ref
}
