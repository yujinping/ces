package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// releaseDriver：GitHub Release 安装，精确版本（可升可降）。
// Resolve 查 release → 选平台资产 → 用 sums 拿 sha256；
// Apply 下载到 $SKILLS_CACHE/blobs/<sha256> 复用 → 校验 → 原子替换 → 备份旧版。
type releaseDriver struct {
	api    string
	mirror string
	cache  string
	client *http.Client
}

func newReleaseDriver(cfg config) *releaseDriver {
	return &releaseDriver{
		api:    cfg.ghAPI(),
		mirror: cfg.ghMirror(),
		cache:  blobCacheDir(),
		client: &http.Client{Timeout: 5 * time.Minute},
	}
}

func blobCacheDir() string {
	if env := os.Getenv("SKILLS_CACHE"); env != "" {
		return filepath.Join(env, "blobs")
	}
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, "skills", "blobs")
}

type ghRelease struct {
	TagName string    `json:"tag_name"`
	Assets  []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
}

func (d *releaseDriver) fetchRelease(repo, tag string) (ghRelease, error) {
	url := fmt.Sprintf("%s/repos/%s/releases/latest", d.api, repo)
	if tag != "" {
		url = fmt.Sprintf("%s/repos/%s/releases/tags/%s", d.api, repo, tag)
	}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return ghRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := d.client.Do(req)
	if err != nil {
		return ghRelease{}, fmt.Errorf("查询 release 失败 %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ghRelease{}, fmt.Errorf("查询 release 失败 %s: HTTP %d", url, resp.StatusCode)
	}
	var rel ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return ghRelease{}, fmt.Errorf("解析 release 响应失败 %s: %w", url, err)
	}
	return rel, nil
}

// Resolve 补全 version 与当前平台 artifact（name + sha256）。
// want="" 或 "latest" 取最新 release；否则按 source.tag 模板展开到指定版本。
func (d *releaseDriver) Resolve(u Unit, want string) (Unit, error) {
	plat := currentPlatform()
	want = strings.TrimSpace(want)
	var rel ghRelease
	var err error
	if want == "" || want == "latest" {
		rel, err = d.fetchRelease(u.Source.Repo, "")
	} else {
		tag := expandTemplate(u.Source.Tag, templateVars(want, plat))
		if tag == "" {
			tag = "v" + want
		}
		rel, err = d.fetchRelease(u.Source.Repo, tag)
	}
	if err != nil {
		return u, err
	}
	version := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	if version == "" {
		return u, fmt.Errorf("%s: release 没有 tag_name", u.Source.Repo)
	}
	vars := templateVars(version, plat)
	assetName := expandTemplate(u.Source.Asset, vars)
	if assetName == "" {
		return u, fmt.Errorf("%s: source.asset 为空", u.ID)
	}
	assetURL := ""
	for _, a := range rel.Assets {
		if a.Name == assetName {
			assetURL = a.URL
			break
		}
	}
	if assetURL == "" {
		names := make([]string, 0, len(rel.Assets))
		for _, a := range rel.Assets {
			names = append(names, a.Name)
		}
		return u, fmt.Errorf("%s@%s: release 里没有资产 %q（有：%s）", u.Source.Repo, rel.TagName, assetName, strings.Join(names, ", "))
	}
	sumsName := expandTemplate(u.Source.Sums, vars)
	if sumsName == "" {
		return u, fmt.Errorf("%s: source.sums 为空", u.ID)
	}
	sumsBody, err := d.fetchAsset(rel, sumsName)
	if err != nil {
		return u, fmt.Errorf("%s@%s: %w", u.Source.Repo, rel.TagName, err)
	}
	sum := sumsLookup(string(sumsBody), assetName)
	if sum == "" {
		return u, fmt.Errorf("%s@%s: %s 里没有 %s 的 sha256", u.Source.Repo, rel.TagName, sumsName, assetName)
	}
	if u.Artifacts == nil {
		u.Artifacts = map[string]Artifact{}
	}
	u.Version = version
	u.Artifacts[plat] = Artifact{Name: assetName, SHA256: strings.ToLower(sum)}
	return u, nil
}

// fetchAsset 按资产名向 release 的 browser_download_url 取内容（含镜像前缀）。
func (d *releaseDriver) fetchAsset(rel ghRelease, name string) ([]byte, error) {
	for _, a := range rel.Assets {
		if a.Name != name {
			continue
		}
		url := d.mirrorURL(a.URL)
		resp, err := d.client.Get(url)
		if err != nil {
			return nil, fmt.Errorf("下载 %s 失败: %w", name, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("下载 %s 失败: HTTP %d", name, resp.StatusCode)
		}
		return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	}
	return nil, fmt.Errorf("release 里没有资产 %q", name)
}

// mirrorURL 只对 github.com 的直链加镜像前缀（API 返回的 browser_download_url 与构造的下载地址）。
func (d *releaseDriver) mirrorURL(u string) string {
	if d.mirror == "" || !strings.HasPrefix(u, "https://github.com/") {
		return u
	}
	return d.mirror + "/" + u
}

// assetURL 构造资产下载地址：{mirror?}/https://github.com/<repo>/releases/download/<tag>/<asset>
func (d *releaseDriver) assetURL(u Unit, assetName string) string {
	tag := expandTemplate(u.Source.Tag, templateVars(u.Version, currentPlatform()))
	if tag == "" {
		tag = "v" + u.Version
	}
	raw := fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", u.Source.Repo, tag, assetName)
	return d.mirrorURL(raw)
}

// sumsLookup 在 SHA256SUMS 风格文本里找同名文件的 sha256（GNU/busybox/shasum 都兼容）。
func sumsLookup(body, name string) string {
	for _, line := range strings.Split(body, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sum := fields[0]
		if !sha256Re.MatchString(sum) {
			continue
		}
		file := strings.TrimPrefix(fields[len(fields)-1], "*")
		file = strings.TrimPrefix(file, "./")
		if file == name {
			return sum
		}
	}
	return ""
}

// ensureBlob 把校验过的资产放进 $SKILLS_CACHE/blobs/<sha256>；命中即复用。
func (d *releaseDriver) ensureBlob(u Unit, art Artifact) (string, error) {
	if err := os.MkdirAll(d.cache, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(d.cache, art.SHA256)
	if sum, err := fileSHA256(path); err == nil && strings.EqualFold(sum, art.SHA256) {
		return path, nil
	}
	url := d.assetURL(u, art.Name)
	resp, err := d.client.Get(url)
	if err != nil {
		return "", fmt.Errorf("下载 %s 失败: %w", art.Name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载 %s 失败: HTTP %d", art.Name, resp.StatusCode)
	}
	tmp, err := os.CreateTemp(d.cache, ".blob-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), resp.Body); err != nil {
		tmp.Close()
		return "", fmt.Errorf("下载 %s 失败: %w", art.Name, err)
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, art.SHA256) {
		return "", fmt.Errorf("校验失败：%s 的 sha256 期望 %s，实际 %s（拒绝安装）", art.Name, art.SHA256, got)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return "", err
	}
	return path, nil
}

// Apply：下载 → 校验 → 解出二进制 → 原子替换（备份 <cmd>.bak-<旧版本>）。
func (d *releaseDriver) Apply(u Unit, pl Plan, opt ApplyOpts) error {
	if opt.DryRun {
		return nil
	}
	art, ok := u.Artifacts[currentPlatform()]
	if !ok {
		return fmt.Errorf("%s: 缺 %s 的 artifact", u.ID, currentPlatform())
	}
	blob, err := d.ensureBlob(u, art)
	if err != nil {
		return err
	}
	payload, err := extractPayload(blob, art.Name, u.Install.Cmd)
	if err != nil {
		return err
	}
	dir := expandHome(u.Install.Dir)
	if dir == "" {
		return fmt.Errorf("%s: install.dir 为空", u.ID)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	target := filepath.Join(dir, u.Install.Cmd)
	tmp, err := os.CreateTemp(dir, "."+u.Install.Cmd+".new-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(payload); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o755); err != nil {
		return err
	}
	// 备份旧版本；旧版本读不出来就叫 .bak
	if _, statErr := os.Stat(target); statErr == nil {
		bak := target + ".bak"
		if p, perr := d.Probe(u); perr == nil && p.Version != "" {
			bak = target + ".bak-" + p.Version
		}
		_ = copyFile(target, bak, 0o755)
	}
	if err := os.Rename(tmpName, target); err != nil {
		return err
	}
	return nil
}

// extractPayload 从资产里解出要安装的二进制内容。
// 支持裸二进制、.tar.gz/.tgz、.zip；归档里优先找 basename == cmd 的文件，否则取唯一普通文件。
func extractPayload(blobPath, assetName, cmd string) ([]byte, error) {
	lower := strings.ToLower(assetName)
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return extractFromTarGz(blobPath, cmd)
	case strings.HasSuffix(lower, ".zip"):
		return extractFromZip(blobPath, cmd)
	default:
		return os.ReadFile(blobPath)
	}
}

func isExecutableFile(name string) bool {
	return name != "" && !strings.HasSuffix(name, "/")
}

func pickArchiveMember(candidates []string, cmd string) string {
	for _, n := range candidates {
		if filepath.Base(n) == cmd {
			return n
		}
	}
	if len(candidates) == 1 {
		return candidates[0]
	}
	return ""
}

func extractFromTarGz(blobPath, cmd string) ([]byte, error) {
	f, err := os.Open(blobPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("解压 %s 失败: %w", filepath.Base(blobPath), err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var names []string
	var match []byte
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("读取 tar 失败: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg || !isExecutableFile(hdr.Name) {
			continue
		}
		names = append(names, hdr.Name)
		if filepath.Base(hdr.Name) == cmd {
			b, rerr := io.ReadAll(tr)
			if rerr != nil {
				return nil, rerr
			}
			match = b
		}
	}
	if match != nil {
		return match, nil
	}
	if len(names) == 1 {
		// 只有一个普通文件：重读一次
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		gz2, err := gzip.NewReader(f)
		if err != nil {
			return nil, err
		}
		defer gz2.Close()
		tr2 := tar.NewReader(gz2)
		for {
			hdr, herr := tr2.Next()
			if herr == io.EOF {
				break
			}
			if herr != nil {
				return nil, herr
			}
			if hdr.Typeflag == tar.TypeReg {
				return io.ReadAll(tr2)
			}
		}
	}
	return nil, fmt.Errorf("归档里找不到可执行文件 %q（候选：%s）", cmd, strings.Join(names, ", "))
}

func extractFromZip(blobPath, cmd string) ([]byte, error) {
	zr, err := zip.OpenReader(blobPath)
	if err != nil {
		return nil, fmt.Errorf("解压 zip 失败: %w", err)
	}
	defer zr.Close()
	var names []string
	var chosen *zip.File
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		names = append(names, f.Name)
		if filepath.Base(f.Name) == cmd {
			chosen = f
		}
	}
	if chosen == nil && len(names) == 1 {
		for _, f := range zr.File {
			if !f.FileInfo().IsDir() {
				chosen = f
			}
		}
	}
	if chosen == nil {
		return nil, fmt.Errorf("zip 里找不到可执行文件 %q（候选：%s）", cmd, strings.Join(names, ", "))
	}
	rc, err := chosen.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// Probe：目标目录里有就是已安装；没有但 PATH 里有，记录位置与托管方（用于防误伤），
// 但不当作"本目录已安装"——不然换 --dir 时会误跳过安装。
func (d *releaseDriver) Probe(u Unit) (Probe, error) {
	dir := expandHome(u.Install.Dir)
	target := filepath.Join(dir, u.Install.Cmd)
	p := Probe{Path: target, Manager: "release"}
	if _, err := os.Stat(target); err == nil {
		p.Installed = true
	} else if lp, lerr := exec.LookPath(u.Install.Cmd); lerr == nil {
		real := lp
		if r, rerr := filepath.EvalSymlinks(lp); rerr == nil {
			real = r
		}
		p.Path = real
	}
	if p.Path != "" {
		if real, err := filepath.EvalSymlinks(p.Path); err == nil {
			p.Path = real
		}
		p.Manager = detectManager(p.Path)
		p.Owner = ownerOf(p.Path)
		p.Writable = writableDir(filepath.Dir(p.Path))
	}
	if p.Installed {
		p.Version = probeVersion(p.Path)
	}
	return p, nil
}

func (d *releaseDriver) Plan(u Unit, p Probe) (Plan, error) {
	pl := Plan{From: p.Version, To: u.Version}
	switch {
	case !p.Installed:
		pl.Action = ActionInstall
		pl.Reason = "未安装"
	case p.Version != "" && p.Version == u.Version:
		pl.Action = ActionSkip
		pl.Reason = "已是目标版本"
	case p.Version == "":
		pl.Action = ActionInstall
		pl.Reason = "读不到当前版本，按重装处理"
	case compareVersion(p.Version, u.Version) < 0:
		pl.Action = ActionUpgrade
		pl.Reason = "升级"
	default:
		pl.Action = ActionDowngrade
		pl.Reason = "降级"
	}
	// 防误伤：被 brew/npm 托管（目标目录或 PATH 里发现）或不可写 → 不动文件，给出替代指引。
	if p.Manager != "release" && p.Manager != "unknown" && p.Manager != "" {
		pl.Action = ActionBlocked
		pl.Reason = fmt.Sprintf("由 %s 托管（%s），不替换；请用 %s 自己的命令升级", p.Manager, p.Path, p.Manager)
	}
	if p.Installed && !p.Writable {
		pl.Action = ActionBlocked
		pl.Reason = fmt.Sprintf("安装位置不可写：%s（不自动 sudo）", filepath.Dir(p.Path))
	}
	return pl, nil
}

// Verify：跑安装后的健康检查，输出里要能看到目标版本。
func (d *releaseDriver) Verify(u Unit) error {
	dir := expandHome(u.Install.Dir)
	cmdPath := filepath.Join(dir, u.Install.Cmd)
	if _, err := os.Stat(cmdPath); err != nil {
		return fmt.Errorf("%s: 安装后找不到 %s: %w", u.ID, cmdPath, err)
	}
	line := strings.TrimSpace(u.VerifyCmd)
	if line == "" {
		line = u.Install.Cmd + " --version"
	}
	fields := strings.Fields(line)
	if len(fields) > 0 && fields[0] == u.Install.Cmd {
		fields[0] = cmdPath
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, fields[0], fields[1:]...)
	out, err := cmd.CombinedOutput()
	text := string(out)
	if err != nil {
		return fmt.Errorf("%s: 验证失败 %v: %s", u.ID, err, strings.TrimSpace(text))
	}
	if u.Version != "" && !strings.Contains(text, u.Version) {
		return fmt.Errorf("%s: 验证输出里没有版本 %s: %s", u.ID, u.Version, strings.TrimSpace(text))
	}
	return nil
}

func probeVersion(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").CombinedOutput()
	if err != nil {
		return ""
	}
	return parseVersionOutput(string(out))
}

func detectManager(path string) string {
	switch {
	case strings.Contains(path, "/Cellar/"), strings.Contains(path, "/opt/homebrew/"):
		return "brew"
	case strings.Contains(path, "/node_modules/"):
		return "npm"
	default:
		return "release"
	}
}

func ownerOf(path string) string {
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d", st.Uid)
}

// writableDir 通过真建一个临时文件判断目录可写（比只看权限位可靠）。
func writableDir(dir string) bool {
	f, err := os.CreateTemp(dir, ".skillctl-write-test-*")
	if err != nil {
		return false
	}
	name := f.Name()
	f.Close()
	_ = os.Remove(name)
	return true
}
