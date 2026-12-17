package main

import (
	"fmt"
	"os"
	"strings"
)

// cmdSync 是 ces sync 的入口：按 --only 分发到 skills / tools。
// 默认 all：仓库没有 tools.lock.d/ 时直接走 skills（零额外读写）。
func cmdSync(args []string) int {
	// self_update=daily|always：在同步前检查并更新 ces 自己；失败只告警不阻断。
	if exe, updated := maybeAutoSelfUpdate(args); updated {
		if rerr := reexecSelf(exe, os.Args); rerr != nil {
			fmt.Fprintf(os.Stderr, "提示: 重新执行失败，继续用当前进程: %v\n", rerr)
		}
	}
	only := "all"
	if v, ok := flagValue(args, "only"); ok {
		only = v
	}
	switch only {
	case "all", "skills", "tools":
	default:
		fmt.Fprintf(os.Stderr, "错误: --only 只支持 all / skills / tools，实际 %q\n", only)
		return 2
	}
	if only == "skills" {
		return cmdSyncSkills(args)
	}
	if only == "tools" {
		return cmdToolSync(args)
	}
	// all
	if !repoHasTools(args) {
		return cmdSyncSkills(args)
	}
	if flagBool(args, "json") {
		fmt.Fprintln(os.Stderr, "错误: --json 与 --only all 不能同时用（输出会混在一起）；请分别用 --only skills / --only tools 取 JSON")
		return 2
	}
	code := cmdSyncSkills(args)
	tcode := cmdToolSync(args)
	if tcode != 0 {
		return tcode
	}
	return code
}

// flagValue 在原始参数里找 --name value / --name=value（不触发 flag 解析，供分发用）。
func flagValue(args []string, name string) (string, bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if a == "--"+name || a == "-"+name {
			if i+1 < len(args) {
				return args[i+1], true
			}
			return "", true
		}
		if strings.HasPrefix(a, "--"+name+"=") {
			return strings.TrimPrefix(a, "--"+name+"="), true
		}
		if strings.HasPrefix(a, "-"+name+"=") {
			return strings.TrimPrefix(a, "-"+name+"="), true
		}
	}
	return "", false
}

// flagBool 判断原始参数里有没有布尔 flag（--json / --json=true）。
func flagBool(args []string, name string) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if a == "--"+name || a == "-"+name {
			return true
		}
		if strings.HasPrefix(a, "--"+name+"=") {
			v := strings.TrimPrefix(a, "--"+name+"=")
			return v == "" || v == "1" || strings.EqualFold(v, "true")
		}
	}
	return false
}

// repoHasTools 判断仓库里有没有 tools.lock.d/（有至少一个 .json 才算）。
func repoHasTools(args []string) bool {
	root := ""
	if v, ok := flagValue(args, "root"); ok {
		root = v
	}
	cfgPath := ""
	if v, ok := flagValue(args, "config"); ok {
		cfgPath = v
	}
	rootDir, err := resolveRoot(root, cfgPath)
	if err != nil {
		return false
	}
	units, uerr := loadToolsDir(rootDir)
	if uerr != nil {
		return false
	}
	return len(units) > 0
}
