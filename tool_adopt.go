package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// cmdToolAdopt 把本机已安装的一个命令登记到 tools.lock.d/<id>.json。
// 流程：command -v → 解析真实路径 → 归类 manager → 读 --version → 生成 Unit。
// 能推断 source 的尽量推断；推不出的用 --repo/--asset/--sums 等显式指定。
func cmdToolAdopt(args []string) int {
	fs := flag.NewFlagSet("tool adopt", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	collectionRepo, collectionRef := addRepositoryFlags(fs)
	cfgPath := fs.String("config", "", "用户配置文件（默认 ~/.config/ces/config.toml）")
	managerFlag := fs.String("manager", "", "覆盖自动归类（release / npm / brew / self）")
	repoFlag := fs.String("repo", "", "GitHub 仓库 owner/name（release / self）")
	tagFlag := fs.String("tag", "", "tag 模板（默认从 release 推断，如 v$VERSION）")
	assetFlag := fs.String("asset", "", "资产名模板（默认按平台自动推断）")
	sumsFlag := fs.String("sums", "", "校验和文件名（默认自动查找）")
	selfUpdateCmd := fs.String("self-update-cmd", "", "manager=self 时的官方自更新命令")
	jsonOut := fs.Bool("json", false, "以 JSON 输出 Unit")
	checkFlag := fs.Bool("check", false, "只打印将生成的 Unit，不发布")
	if !parseOrFail(fs, args) {
		return 2
	}
	if fs.NArg() != 1 {
		return fail(fmt.Errorf("用法: ces tool adopt <cmd> [--repo R] [--manager M] [--check]"))
	}
	cmdName := strings.TrimSpace(fs.Arg(0))
	if !nameRe.MatchString(cmdName) {
		return fail(fmt.Errorf("命令名 %q 不能作为工具 id（只允许小写字母、数字、连字符）", cmdName))
	}

	ctx, err := loadManagedRepository(*collectionRepo, *collectionRef, *cfgPath)
	if err != nil {
		return fail(err)
	}
	autopush := ctx.cfg.toolAutopush()
	var store *pendingStore
	if !*checkFlag {
		if err := ctx.manager.ValidateWritable(ctx.target); err != nil {
			return fail(err)
		}
		store, err = ctx.pendingStore()
		if err != nil {
			return fail(err)
		}
		reportOtherPending(store, ctx.target)
		if autopush {
			issues, ferr := flushPendingForTarget(ctx, store, *jsonOut)
			if ferr != nil {
				return fail(ferr)
			}
			if issue := issues[cmdName]; issue != nil {
				return fail(issue)
			}
			if rerr := ctx.refresh(); rerr != nil {
				return fail(rerr)
			}
		} else if rec, ok, gerr := store.Get(ctx.target.Repo, ctx.target.Ref, cmdName); gerr != nil {
			return fail(gerr)
		} else if ok {
			return fail(fmt.Errorf("已有待发布版本 %s；当前未允许推送，先发布后再 adopt", rec.Unit.Version))
		}
	}

	path, err := exec.LookPath(cmdName)
	if err != nil {
		return fail(fmt.Errorf("PATH 里找不到命令 %q；请先安装，或用 PATH 指到它所在目录", cmdName))
	}
	real := path
	if r, rerr := filepath.EvalSymlinks(path); rerr == nil {
		real = r
	}

	manager := strings.TrimSpace(*managerFlag)
	if manager == "" {
		manager = detectManager(real)
	}
	if !toolManagers[manager] {
		return fail(fmt.Errorf("manager %q 不合法（release / npm / brew / self）", manager))
	}

	u := Unit{
		Kind:    "tool",
		ID:      cmdName,
		Manager: manager,
		Install: InstallSpec{Cmd: cmdName},
	}
	version := probeVersion(real)
	if version == "" {
		// 某些命令的版本号输出格式特殊：显式版本仍可手写，但 adopt 需要能读出版本。
		return fail(fmt.Errorf("无法从 %s --version 读出 semver 版本；请检查命令是否支持 --version", real))
	}
	u.Version = version

	switch manager {
	case "npm":
		pkg := npmPackageFromPath(real)
		if pkg == "" {
			return fail(fmt.Errorf("%s 不在 node_modules 下，无法推断 npm 包名", real))
		}
		u.Source.Package = pkg
	case "brew":
		formula := brewFormulaFromPath(real)
		if formula == "" {
			formula = cmdName
		}
		u.Source.Formula = formula
	case "self":
		repo := strings.TrimSpace(*repoFlag)
		if repo == "" {
			repo = inferRepoFromOutput(real)
		}
		// ces 登记自身：仓库与官方自更新命令有确定默认值，闭环不需要手写参数。
		if cmdName == "ces" {
			if repo == "" {
				repo = selfUpdateRepo
			}
			if strings.TrimSpace(*selfUpdateCmd) == "" {
				u.SelfUpdateCmd = "ces self update --version $VERSION"
			}
		}
		u.Source.Repo = repo
		if cmd := strings.TrimSpace(*selfUpdateCmd); cmd != "" {
			u.SelfUpdateCmd = cmd
		}
		if u.SelfUpdateCmd == "" {
			return fail(fmt.Errorf("manager=self 需要 --self-update-cmd（如 %q）", cmdName+" self update"))
		}
	case "release":
		src, serr := adoptReleaseSource(ctx.cfg, cmdName, version, real, *repoFlag, *tagFlag, *assetFlag, *sumsFlag)
		if serr != nil {
			return fail(serr)
		}
		u.Source = src
	}

	if verr := validateUnit(u); verr != nil {
		return fail(verr)
	}
	if *checkFlag {
		if *jsonOut {
			printJSON(u)
		} else {
			printJSON(u)
		}
		return 0
	}

	from := ""
	if body, ok, rerr := ctx.snapshot.ReadFile(toolLockRelPath(cmdName)); rerr != nil {
		return fail(rerr)
	} else if ok {
		if current, perr := parseUnit(body, toolLockRelPath(cmdName)); perr == nil {
			from = current.Version
		}
	}
	u.UpdatedBy = ctx.cfg.machineName()
	u.UpdatedAt = nowUTC()
	rec := pendingPublication{
		ID:         cmdName,
		Repository: ctx.target.Repo,
		Ref:        ctx.target.Ref,
		BaseCommit: ctx.snapshot.Commit(),
		Stage:      pendingInstalled,
		Unit:       u,
		InstallDir: filepath.Dir(real),
		Executable: real,
		From:       from,
	}
	if err := store.Save(rec); err != nil {
		return fail(err)
	}
	unpublished := !autopush
	if autopush {
		if err := publishPending(ctx, store, rec, *jsonOut); err != nil {
			return fail(err)
		}
	}
	if *jsonOut {
		printJSON(u)
	} else {
		fmt.Printf("已登记 %s（version %s）\n", filepath.Join(toolsDirName, u.ID+".json"), u.Version)
		if unpublished {
			fmt.Printf("%s: 已保存待发布版本 %s，尚未发布到集合仓库\n", u.ID, u.Version)
		}
	}
	return 0
}

// npmPackageFromPath 从真实路径里还原 npm 包名：
// .../lib/node_modules/@scope/lint/bin/lint → @scope/lint
func npmPackageFromPath(real string) string {
	p := filepath.ToSlash(real)
	const marker = "/node_modules/"
	i := strings.Index(p, marker)
	if i < 0 {
		return ""
	}
	rest := p[i+len(marker):]
	parts := strings.Split(rest, "/")
	if len(parts) == 0 || parts[0] == "" {
		return ""
	}
	if strings.HasPrefix(parts[0], "@") {
		if len(parts) < 2 || parts[1] == "" {
			return ""
		}
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}

// brewFormulaFromPath 从 Homebrew Cellar 路径里取 formula：.../Cellar/jq/1.7.0/bin/jq → jq
func brewFormulaFromPath(real string) string {
	p := filepath.ToSlash(real)
	parts := strings.Split(strings.Trim(p, "/"), "/")
	for i, part := range parts {
		if part == "Cellar" && i+1 < len(parts) {
			return parts[i+1]
		}
	}
	return ""
}

var githubRepoRe = regexp.MustCompile(`github\.com/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)`)

// inferRepoFromOutput 尝试从 `cmd --version` 输出里的 github.com URL 猜 owner/name。
func inferRepoFromOutput(real string) string {
	out := runVersionOutput(real)
	m := githubRepoRe.FindStringSubmatch(out)
	if len(m) < 2 {
		return ""
	}
	repo := strings.TrimSuffix(m[1], ".git")
	repo = strings.TrimRight(repo, ".,;)")
	return repo
}

func runVersionOutput(real string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, real, "--version")
	out, _ := cmd.CombinedOutput()
	return string(out)
}

// adoptReleaseSource 为 release 工具推断 source：repo/tag/asset/sums 模板。
func adoptReleaseSource(cfg config, cmdName, version, real, repoFlag, tagFlag, assetFlag, sumsFlag string) (Source, error) {
	repo := strings.TrimSpace(repoFlag)
	if repo == "" {
		repo = inferRepoFromOutput(real)
	}
	if repo == "" {
		return Source{}, fmt.Errorf("无法推断 GitHub 仓库，请用 --repo owner/name 指定")
	}
	src := Source{Repo: repo}
	plat := currentPlatform()
	vars := templateVars(version, plat)

	tagTpl := strings.TrimSpace(tagFlag)
	assetTpl := strings.TrimSpace(assetFlag)
	sumsTpl := strings.TrimSpace(sumsFlag)

	needRelease := assetTpl == "" || sumsTpl == ""
	if !needRelease {
		if tagTpl == "" {
			tagTpl = "v$VERSION"
		}
		src.Tag, src.Asset, src.Sums = tagTpl, assetTpl, sumsTpl
		return src, nil
	}

	gh := newReleaseDriver(cfg)
	var rel ghRelease
	var ferr error
	switch {
	case tagTpl != "":
		rel, ferr = gh.fetchRelease(repo, expandTemplate(tagTpl, vars))
	default:
		// 先按已安装版本猜 v<version>，失败再退回 latest（并确认版本一致）。
		rel, ferr = gh.fetchRelease(repo, "v"+version)
		if ferr != nil {
			rel, ferr = gh.fetchRelease(repo, "")
		}
	}
	if ferr != nil {
		return Source{}, ferr
	}
	if got := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v"); got != "" && got != version {
		return Source{}, fmt.Errorf("%s 的 release tag %q 与已安装版本 %s 不一致，无法自动推断", repo, rel.TagName, version)
	}
	if tagTpl == "" {
		tagTpl = inferTagTemplate(rel.TagName, version)
	}
	if tagTpl == "" {
		tagTpl = "v$VERSION"
	}

	if assetTpl == "" {
		name, aerr := pickAdoptAsset(rel.Assets, cmdName, version, plat)
		if aerr != nil {
			return Source{}, aerr
		}
		assetTpl = templatizeAssetName(name, version, plat)
		if sumsTpl == "" {
			sumsTpl = findSumsAsset(gh, rel, name)
			if sumsTpl == "" {
				return Source{}, fmt.Errorf("%s@%s: 找不到包含 %s 的校验和文件；请用 --sums 指定", repo, rel.TagName, name)
			}
		}
	}
	if sumsTpl == "" {
		assetName := expandTemplate(assetTpl, vars)
		sumsTpl = findSumsAsset(gh, rel, assetName)
		if sumsTpl == "" {
			return Source{}, fmt.Errorf("%s@%s: 找不到包含 %s 的校验和文件；请用 --sums 指定", repo, rel.TagName, assetName)
		}
	}
	src.Tag, src.Asset, src.Sums = tagTpl, assetTpl, sumsTpl
	return src, nil
}

// inferTagTemplate 把 release tag 里的版本号替换成 $VERSION（v1.2.3 → v$VERSION）。
func inferTagTemplate(tag, version string) string {
	tag = strings.TrimSpace(tag)
	if tag == "" || version == "" || !strings.Contains(tag, version) {
		return ""
	}
	return strings.Replace(tag, version, "$VERSION", 1)
}

func isChecksumAsset(name string) bool {
	l := strings.ToLower(name)
	return strings.Contains(l, "sha256") || strings.Contains(l, "checksum") || strings.Contains(l, "sums")
}

func platformArchAliases(osName, arch string) []string {
	switch arch {
	case "amd64":
		return []string{"amd64", "x86_64", "x64"}
	case "arm64":
		return []string{"arm64", "aarch64"}
	case "arm":
		return []string{"armv7", "armhf", "arm"}
	default:
		return []string{arch}
	}
}

func assetMatchesPlatform(name, osName, arch, triple string) bool {
	l := strings.ToLower(name)
	if triple != "" && strings.Contains(l, strings.ToLower(triple)) {
		return true
	}
	if osName == "" || !strings.Contains(l, strings.ToLower(osName)) {
		return false
	}
	for _, a := range platformArchAliases(osName, arch) {
		if strings.Contains(l, strings.ToLower(a)) {
			return true
		}
	}
	return false
}

// pickAdoptAsset 从 release 资产里挑出当前平台的资产名（排除校验和文件）。
func pickAdoptAsset(assets []ghAsset, cmdName, version, plat string) (string, error) {
	osName, arch := "", ""
	if i := strings.Index(plat, "-"); i > 0 {
		osName, arch = plat[:i], plat[i+1:]
	}
	triple := triples[plat]

	var candidates []string
	var withVersion []string
	var allNonSum []string
	for _, a := range assets {
		if isChecksumAsset(a.Name) {
			continue
		}
		allNonSum = append(allNonSum, a.Name)
		if !assetMatchesPlatform(a.Name, osName, arch, triple) {
			continue
		}
		candidates = append(candidates, a.Name)
		if strings.Contains(a.Name, version) {
			withVersion = append(withVersion, a.Name)
		}
	}
	pick := withVersion
	if len(pick) == 0 {
		pick = candidates
	}
	if len(pick) == 0 && len(allNonSum) == 1 {
		// 只有一个非校验和资产：没有平台标记也认它（有些仓库资产名不带平台）。
		pick = allNonSum
	}
	if len(pick) == 0 {
		names := make([]string, 0, len(assets))
		for _, a := range assets {
			names = append(names, a.Name)
		}
		return "", fmt.Errorf("release 里没有匹配 %s 的资产（有：%s）；请用 --asset 指定", plat, strings.Join(names, ", "))
	}
	if len(pick) > 1 {
		var byCmd []string
		for _, n := range pick {
			if strings.Contains(strings.ToLower(n), strings.ToLower(cmdName)) {
				byCmd = append(byCmd, n)
			}
		}
		if len(byCmd) == 1 {
			return byCmd[0], nil
		}
		if len(byCmd) > 1 {
			pick = byCmd
		}
	}
	if len(pick) > 1 {
		sort.Strings(pick)
		return "", fmt.Errorf("匹配 %s 的资产不止一个（%s）；请用 --asset 指定", plat, strings.Join(pick, ", "))
	}
	return pick[0], nil
}

// templatizeAssetName 把资产名里的版本/平台信息换回模板变量。
// demo-1.2.3-darwin-amd64 → demo-$VERSION-$OS-$ARCH
// rust-anything-v6.1.0-x86_64-apple-darwin.tar.gz → rust-anything-v$VERSION-$TRIPLE.tar.gz
func templatizeAssetName(name, version, plat string) string {
	out := name
	if version != "" {
		out = strings.ReplaceAll(out, version, "$VERSION")
	}
	vars := templateVars(version, plat)
	if triple := vars["TRIPLE"]; triple != "" && strings.Contains(strings.ToLower(out), strings.ToLower(triple)) {
		out = replaceFold(out, triple, "$TRIPLE")
	}
	osName := vars["OS"]
	arch := vars["ARCH"]
	if osName != "" {
		out = replaceFold(out, osName, "$OS")
	}
	if arch != "" {
		for _, alias := range platformArchAliases(osName, arch) {
			if alias == "arm" && arch != "arm" {
				continue
			}
			if strings.Contains(strings.ToLower(out), strings.ToLower(alias)) {
				out = replaceFold(out, alias, "$ARCH")
				break
			}
		}
	}
	return out
}

// replaceFold 不分大小写替换所有出现。
func replaceFold(s, old, new string) string {
	if old == "" {
		return s
	}
	lowerS := strings.ToLower(s)
	lowerOld := strings.ToLower(old)
	var b strings.Builder
	for {
		i := strings.Index(lowerS, lowerOld)
		if i < 0 {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:i])
		b.WriteString(new)
		s = s[i+len(old):]
		lowerS = lowerS[i+len(old):]
	}
	return b.String()
}

// findSumsAsset 在 release 资产里找一个校验和文件，确认里面登记了目标资产。
func findSumsAsset(gh *releaseDriver, rel ghRelease, assetName string) string {
	var candidates []string
	for _, a := range rel.Assets {
		if isChecksumAsset(a.Name) {
			candidates = append(candidates, a.Name)
		}
	}
	for _, name := range candidates {
		body, err := gh.fetchAsset(rel, name)
		if err != nil {
			continue
		}
		if sumsLookup(string(body), assetName) != "" {
			return name
		}
	}
	return ""
}
