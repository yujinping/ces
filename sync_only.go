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
		// Continue below so repository mode can share one loaded snapshot.
	}
	if root, ok := flagValue(args, "root"); ok {
		rootDir, err := findRoot(expandHome(strings.TrimSpace(root)))
		if err != nil {
			return fail(fmt.Errorf("--root %s: %w", root, err))
		}
		return syncWorkspace(rootDir, args, only)
	}
	repoOverride, err := syncRepositoryOverride(args)
	if err != nil {
		return fail(err)
	}
	ref, _ := flagValue(args, "ref")
	cfgPath, _ := flagValue(args, "config")
	ctx, err := loadManagedRepository(repoOverride, ref, cfgPath)
	if err != nil {
		return fail(err)
	}
	if only == "skills" {
		return syncSkillsWithRepository(ctx, args)
	}
	if only == "tools" {
		return toolSyncWithRepository(ctx, args)
	}
	hasTools, err := repositoryHasTools(ctx)
	if err != nil {
		return fail(err)
	}
	if hasTools && flagBool(args, "json") {
		fmt.Fprintln(os.Stderr, "错误: --json 与同时包含技能和工具的 --only all 不能一起用；请分别用 --only skills / --only tools 取 JSON")
		return 2
	}
	code := syncSkillsWithRepository(ctx, args)
	if !hasTools {
		return code
	}
	tcode := toolSyncWithRepository(ctx, args)
	if tcode != 0 {
		return tcode
	}
	return code
}

func syncWorkspace(root string, args []string, only string) int {
	if only == "skills" {
		return cmdSyncSkills(args)
	}
	if only == "tools" {
		return cmdToolSyncWorkspace(root, args)
	}
	hasTools, err := workspaceHasTools(root)
	if err != nil {
		return fail(err)
	}
	if hasTools && flagBool(args, "json") {
		fmt.Fprintln(os.Stderr, "错误: --json 与同时包含技能和工具的 --only all 不能一起用；请分别用 --only skills / --only tools 取 JSON")
		return 2
	}
	code := cmdSyncSkills(args)
	if !hasTools {
		return code
	}
	tcode := cmdToolSyncWorkspace(root, args)
	if tcode != 0 {
		return tcode
	}
	return code
}

func syncRepositoryOverride(args []string) (string, error) {
	repo, _ := flagValue(args, "repository")
	from, hasFrom := flagValue(args, "from")
	repo = strings.TrimSpace(repo)
	from = strings.TrimSpace(from)
	if hasFrom {
		if repo != "" && repo != from {
			return "", fmt.Errorf("--from 与 --repository 不能同时指定不同地址")
		}
		repo = from
		fmt.Fprintln(os.Stderr, "提示: --from 已弃用，请改用 --repository")
	}
	return repo, nil
}

func repositoryHasTools(ctx *managedRepository) (bool, error) {
	units, err := ctx.snapshot.LoadTools()
	if err != nil {
		return false, err
	}
	return len(units) > 0, nil
}

func workspaceHasTools(root string) (bool, error) {
	units, err := loadToolsDir(root)
	if err != nil {
		return false, err
	}
	return len(units) > 0, nil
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
