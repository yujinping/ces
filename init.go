package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// cmdInit 为新机器写用户配置（~/.config/skills/config.toml）：
// remote + 机器名，可选安装目录与工具目录。
func cmdInit(args []string) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	repo := fs.String("repo", "", "技能仓库地址（remote.repo）")
	ref := fs.String("ref", "main", "技能仓库 ref（remote.ref）")
	installDir := fs.String("dir", "", "技能安装目录（install.dir，默认 ~/.agents/skills）")
	machine := fs.String("machine", "", "机器名（machine.name，默认主机名）")
	toolsDir := fs.String("tools-dir", "", "工具安装目录（tools.dir，默认 ~/.local/bin）")
	cfgPath := fs.String("config", "", "配置文件路径（默认 ~/.config/skills/config.toml）")
	force := fs.Bool("force", false, "覆盖已有配置文件")
	jsonOut := fs.Bool("json", false, "以 JSON 输出")
	if !parseOrFail(fs, args) {
		return 2
	}
	if fs.NArg() != 0 {
		return fail(fmt.Errorf("用法: skills init [--repo URL] [--ref REF] [--dir DIR] [--machine NAME]"))
	}

	path := strings.TrimSpace(*cfgPath)
	if path == "" {
		path = defaultUserConfigPath()
	}
	path = expandHome(path)
	if _, err := os.Stat(path); err == nil && !*force {
		return fail(fmt.Errorf("配置文件 %s 已存在；改参数或用 --force 覆盖", path))
	} else if err != nil && !os.IsNotExist(err) {
		return fail(fmt.Errorf("检查配置文件 %s 失败: %w", path, err))
	}

	name := strings.TrimSpace(*machine)
	if name == "" {
		if h, err := osHostname(); err == nil && strings.TrimSpace(h) != "" {
			name = h
		} else {
			name = "unknown"
		}
	}
	repoVal := strings.TrimSpace(*repo)
	refVal := strings.TrimSpace(*ref)
	if refVal == "" {
		refVal = "main"
	}
	installVal := strings.TrimSpace(*installDir)
	toolsVal := strings.TrimSpace(*toolsDir)

	content := renderInitConfig(name, repoVal, refVal, installVal, toolsVal)

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fail(fmt.Errorf("创建配置目录失败: %w", err))
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.toml")
	if err != nil {
		return fail(fmt.Errorf("创建临时配置失败: %w", err))
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, werr := tmp.WriteString(content); werr != nil {
		tmp.Close()
		return fail(werr)
	}
	if cerr := tmp.Close(); cerr != nil {
		return fail(cerr)
	}
	if cerr := os.Chmod(tmpName, 0o644); cerr != nil {
		return fail(cerr)
	}
	// 写前自检：保证生成的配置能被 loadConfig 读回且通过校验。
	if _, _, verr := loadConfigAt(tmpName); verr != nil {
		return fail(fmt.Errorf("生成的配置不合法: %w", verr))
	}
	if rerr := os.Rename(tmpName, path); rerr != nil {
		return fail(fmt.Errorf("写入配置 %s 失败: %w", path, rerr))
	}

	if *jsonOut {
		printJSON(struct {
			Path       string `json:"path"`
			Repo       string `json:"repo"`
			Ref        string `json:"ref"`
			Machine    string `json:"machine"`
			InstallDir string `json:"install_dir,omitempty"`
			ToolsDir   string `json:"tools_dir,omitempty"`
		}{path, repoVal, refVal, name, installVal, toolsVal})
		return 0
	}
	fmt.Printf("已写入 %s\n", path)
	return 0
}

// renderInitConfig 生成最小可读的 TOML；只写用户给出的字段，空段省略。
func renderInitConfig(machine, repo, ref, installDir, toolsDir string) string {
	var b strings.Builder
	b.WriteString("[machine]\n")
	b.WriteString("name = " + strconv.Quote(machine) + "\n")
	if repo != "" {
		b.WriteString("\n[remote]\n")
		b.WriteString("repo = " + strconv.Quote(repo) + "\n")
		b.WriteString("ref = " + strconv.Quote(ref) + "\n")
	}
	if installDir != "" {
		b.WriteString("\n[install]\n")
		b.WriteString("dir = " + strconv.Quote(installDir) + "\n")
	}
	if toolsDir != "" {
		b.WriteString("\n[tools]\n")
		b.WriteString("dir = " + strconv.Quote(toolsDir) + "\n")
	}
	return b.String()
}
