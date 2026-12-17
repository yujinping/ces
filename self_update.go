package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	selfUpdateRepo      = "yujinping/ces"
	selfUpdateChecksums = "checksums.txt"
	selfUpdateCacheFile = "self-update.json"
)

// selfUpdateInfo 是一次自更新查询的结果。
type selfUpdateInfo struct {
	Current string `json:"current"`
	Latest  string `json:"latest"`
	Update  bool   `json:"update"`
	Tag     string `json:"tag,omitempty"`
	Asset   string `json:"asset,omitempty"`
	URL     string `json:"url,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
}

// selfUpdateRequest 是 runSelfUpdate 的输入；Exe/NoExec 供测试注入。
type selfUpdateRequest struct {
	Check   bool
	Version string
	Config  string
	Exe     string
	JSON    bool
	NoExec  bool
}

func selfUpdateAssetName(goos, goarch string) string {
	name := "ces-" + goos + "-" + goarch
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

// resolveSelfUpdate 选当前平台资产与 sha256。
// want 为空/latest 取最新（releases/latest 跳转取 tag）；否则按指定版本（自动补 v）。
// 只走 github.com 的 release 下载地址（可走镜像），不调 api.github.com。
func resolveSelfUpdate(cfg config, current, want string) (selfUpdateInfo, error) {
	gh := newReleaseDriver(cfg)
	want = strings.TrimSpace(want)
	tag := ""
	if want != "" && want != "latest" {
		tag = want
		if !strings.HasPrefix(tag, "v") {
			tag = "v" + tag
		}
	} else {
		var err error
		tag, err = gh.latestReleaseTag(selfUpdateRepo)
		if err != nil {
			return selfUpdateInfo{}, fmt.Errorf("查最新 release 失败: %w", err)
		}
	}
	latest := strings.TrimPrefix(strings.TrimSpace(tag), "v")
	if latest == "" {
		return selfUpdateInfo{}, fmt.Errorf("%s 的 release 没有 tag_name", selfUpdateRepo)
	}
	assetName := selfUpdateAssetName(runtime.GOOS, runtime.GOARCH)
	sumsBody, serr := gh.fetchReleaseFile(selfUpdateRepo, tag, selfUpdateChecksums)
	if serr != nil {
		return selfUpdateInfo{}, serr
	}
	sum := sumsLookup(string(sumsBody), assetName)
	if sum == "" {
		return selfUpdateInfo{}, fmt.Errorf("%s@%s: %s 里没有 %s 的 sha256", selfUpdateRepo, tag, selfUpdateChecksums, assetName)
	}
	info := selfUpdateInfo{
		Current: current,
		Latest:  latest,
		Tag:     tag,
		Asset:   assetName,
		URL:     gh.releaseDownloadURL(selfUpdateRepo, tag, assetName),
		SHA256:  strings.ToLower(sum),
	}
	if want == "" || want == "latest" {
		info.Update = compareVersion(current, latest) < 0
	} else {
		info.Update = current != latest
	}
	return info, nil
}

// applySelfUpdate 下载并校验资产，成功后原子替换 target；失败不动原文件。
func applySelfUpdate(target string, info selfUpdateInfo, client *http.Client) error {
	if runtime.GOOS == "windows" {
		return fmt.Errorf("Windows 不支持自替换，请手工下载 %s", info.Asset)
	}
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	if strings.TrimSpace(info.URL) == "" {
		return fmt.Errorf("缺少下载地址")
	}
	resp, err := client.Get(info.URL)
	if err != nil {
		return fmt.Errorf("下载 %s 失败: %w", info.Asset, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载 %s 失败: HTTP %d（%s）", info.Asset, resp.StatusCode, info.URL)
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".ces-new-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), resp.Body); err != nil {
		tmp.Close()
		return fmt.Errorf("下载 %s 失败: %w", info.Asset, err)
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, info.SHA256) {
		return fmt.Errorf("校验失败：%s 的 sha256 期望 %s，实际 %s（拒绝替换）", info.Asset, info.SHA256, got)
	}
	if err := os.Chmod(tmpName, 0o755); err != nil {
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return fmt.Errorf("替换 %s 失败: %w", target, err)
	}
	return nil
}

// selfExecutable 返回当前可执行文件的真实路径（软链先解析）。
func selfExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if real, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		return real, nil
	}
	return exe, nil
}

func runSelfUpdate(req selfUpdateRequest) int {
	cfg, _, err := loadUserConfig(req.Config)
	if err != nil {
		return fail(err)
	}
	info, err := resolveSelfUpdate(cfg, version, req.Version)
	if err != nil {
		return fail(err)
	}
	if req.Check {
		if req.JSON {
			printJSON(info)
		} else if info.Update {
			fmt.Printf("有更新: %s -> %s\n", version, info.Latest)
		} else {
			fmt.Printf("已是最新版本 %s\n", info.Latest)
		}
		if info.Update {
			return 1
		}
		return 0
	}
	if !info.Update {
		if req.JSON {
			printJSON(info)
		} else {
			fmt.Printf("已是最新版本 %s\n", info.Latest)
		}
		return 0
	}
	exe := req.Exe
	if exe == "" {
		exe, err = selfExecutable()
		if err != nil {
			return fail(err)
		}
	}
	if err := applySelfUpdate(exe, info, nil); err != nil {
		return fail(err)
	}
	if req.JSON {
		printJSON(info)
	} else {
		fmt.Printf("已更新 ces %s -> %s\n", version, info.Latest)
	}
	if !req.NoExec && runtime.GOOS != "windows" {
		if rerr := reexecSelf(exe, os.Args); rerr != nil {
			fmt.Fprintf(os.Stderr, "提示: 新版本已安装，重新执行失败: %v\n", rerr)
		}
	}
	return 0
}

// ---- sync 前自动自更新 ----

type selfUpdateCache struct {
	CheckedAt string `json:"checked_at"`
	Latest    string `json:"latest,omitempty"`
}

func selfUpdateCachePath() string {
	return filepath.Join(cesCacheDir(), selfUpdateCacheFile)
}

func readSelfUpdateCache() (selfUpdateCache, bool) {
	b, err := os.ReadFile(selfUpdateCachePath())
	if err != nil {
		return selfUpdateCache{}, false
	}
	var c selfUpdateCache
	if json.Unmarshal(b, &c) != nil {
		return selfUpdateCache{}, false
	}
	return c, true
}

func writeSelfUpdateCache(c selfUpdateCache) {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return
	}
	path := selfUpdateCachePath()
	if os.MkdirAll(filepath.Dir(path), 0o755) != nil {
		return
	}
	_ = writeFileAtomic(path, append(b, '\n'), 0o644)
}

// cacheFresh：daily 模式下 24 小时内不重复查询。
func cacheFresh(c selfUpdateCache, now time.Time, maxAge time.Duration) bool {
	if c.CheckedAt == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, c.CheckedAt)
	if err != nil {
		return false
	}
	return now.Sub(t) < maxAge
}

// autoSelfUpdate 按配置检查并替换本机二进制；返回是否真的更新了。
func autoSelfUpdate(cfg config, exe string, now time.Time) bool {
	if strings.TrimSpace(os.Getenv("CES_NO_SELF_UPDATE")) != "" {
		return false
	}
	mode := cfg.Tools.SelfUpdate
	if mode == "" || mode == "off" {
		return false
	}
	maxAge := 24 * time.Hour
	if mode == "always" {
		maxAge = 0
	}
	if c, ok := readSelfUpdateCache(); ok && cacheFresh(c, now, maxAge) {
		return false
	}
	info, err := resolveSelfUpdate(cfg, version, "")
	if err != nil {
		fmt.Fprintf(os.Stderr, "提示: 检查 ces 更新失败: %v\n", err)
		writeSelfUpdateCache(selfUpdateCache{CheckedAt: now.Format(time.RFC3339)})
		return false
	}
	if !info.Update {
		writeSelfUpdateCache(selfUpdateCache{CheckedAt: now.Format(time.RFC3339), Latest: info.Latest})
		return false
	}
	if err := applySelfUpdate(exe, info, nil); err != nil {
		fmt.Fprintf(os.Stderr, "提示: 自动更新 ces 失败: %v\n", err)
		writeSelfUpdateCache(selfUpdateCache{CheckedAt: now.Format(time.RFC3339), Latest: info.Latest})
		return false
	}
	writeSelfUpdateCache(selfUpdateCache{CheckedAt: now.Format(time.RFC3339), Latest: info.Latest})
	fmt.Fprintf(os.Stderr, "提示: 已自动更新 ces %s -> %s，用新版本继续\n", version, info.Latest)
	return true
}

// maybeAutoSelfUpdate 从 sync 的参数里取配置并做自动检查；返回 exe 与是否更新。
func maybeAutoSelfUpdate(args []string) (string, bool) {
	if flagBool(args, "dry-run") || strings.TrimSpace(os.Getenv("CES_NO_SELF_UPDATE")) != "" {
		return "", false
	}
	cfg, ok := autoUpdateConfig(args)
	if !ok || cfg.Tools.SelfUpdate == "off" {
		return "", false
	}
	exe, err := selfExecutable()
	if err != nil {
		return "", false
	}
	return exe, autoSelfUpdate(cfg, exe, time.Now())
}

// autoUpdateConfig 以用户配置为本机设置来源；仓库旧字段只作兼容后备。
func autoUpdateConfig(args []string) (config, bool) {
	cfgPath, _ := flagValue(args, "config")
	userCfg, userPath, err := loadUserConfig(cfgPath)
	if err != nil {
		return config{}, false
	}
	if root, ok := flagValue(args, "root"); ok {
		if rootDir, rerr := findRoot(expandHome(root)); rerr == nil {
			if repoCfg, _, cerr := loadConfig(rootDir, ""); cerr == nil {
				merged, _ := mergeMachineConfig(userCfg, repoCfg, filepath.Join(rootDir, configRelPath))
				return merged, true
			}
		}
	}
	repoOverride, _ := flagValue(args, "repository")
	if from, ok := flagValue(args, "from"); ok && strings.TrimSpace(from) != "" {
		repoOverride = from
	}
	ref, _ := flagValue(args, "ref")
	if target, terr := repositoryTargetFor(userCfg, repoOverride, ref, userPath); terr == nil {
		if manager, merr := newRepositoryManager(); merr == nil {
			if snap, serr := manager.Snapshot(target); serr == nil {
				if repoCfg, cerr := snap.LoadConfig(); cerr == nil {
					merged, _ := mergeMachineConfig(userCfg, repoCfg, target.Repo+"@"+shortSHA(snap.Commit())+":"+configRelPath)
					return merged, true
				}
			}
		}
	}
	return userCfg, true
}

func cmdSelfUpdate(args []string) int {
	fs := flag.NewFlagSet("self update", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	cfgPath := fs.String("config", "", "配置文件（默认 ~/.config/ces/config.toml）")
	check := fs.Bool("check", false, "只检查是否有新版本（有更新退出 1）")
	want := fs.String("version", "", "更新到指定版本（默认最新）")
	jsonOut := fs.Bool("json", false, "以 JSON 输出")
	if !parseOrFail(fs, args) {
		return 2
	}
	if fs.NArg() != 0 {
		return fail(fmt.Errorf("用法: ces self update [--check] [--version V] [--json]"))
	}
	return runSelfUpdate(selfUpdateRequest{Check: *check, Version: *want, Config: *cfgPath, JSON: *jsonOut})
}
