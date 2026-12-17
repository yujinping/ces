package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
)

// cmdToolRollback 把 tools.lock.d/<id>.json 沿 git 历史退回上一版，再 sync --only tools。
// 不做复杂历史遍历：只看 HEAD 可达、碰过该锁文件的提交。
func cmdToolRollback(args []string) int {
	fs := flag.NewFlagSet("tool rollback", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	root := fs.String("root", "", "仓库根目录（默认向上查找）")
	cfgPath := fs.String("config", "", "配置文件（默认仓库 config 或 ~/.config/ces/config.toml）")
	dir := fs.String("dir", "", "工具安装目录（默认配置 [tools].dir）")
	to := fs.String("to", "", "回滚到指定版本（默认上一版）")
	dry := fs.Bool("dry-run", false, "只显示将回滚到的版本，不改锁、不安装")
	if !parseOrFail(fs, args) {
		return 2
	}
	if fs.NArg() != 1 {
		return fail(fmt.Errorf("用法: ces tool rollback <id> [--to V] [--dry-run]"))
	}
	id := strings.TrimSpace(fs.Arg(0))
	if !nameRe.MatchString(id) {
		return fail(fmt.Errorf("工具 id %q 不合法（小写字母、数字、连字符）", id))
	}
	rootDir := ""
	if v := strings.TrimSpace(*root); v != "" {
		rootDir = expandHome(v)
	} else {
		r, rerr := resolveRoot("", *cfgPath)
		if rerr != nil {
			return fail(rerr)
		}
		rootDir = r
	}

	rel := toolLockRelPath(id)
	curPath := unitPath(rootDir, id)
	curBody, err := os.ReadFile(curPath)
	if err != nil {
		if os.IsNotExist(err) {
			return fail(fmt.Errorf("tools.lock.d 里没有 %q", id))
		}
		return fail(err)
	}
	cur, err := parseUnit(curBody, curPath)
	if err != nil {
		return fail(err)
	}

	hashes, err := runGit(rootDir, "log", "--format=%H", "--", rel)
	if err != nil {
		return fail(fmt.Errorf("读取 %s 的 git 历史失败: %v", rel, err))
	}
	commits := nonEmptyLines(hashes)
	if len(commits) == 0 {
		return fail(fmt.Errorf("%s 还没有提交历史，无法回滚", rel))
	}

	// 基线用 HEAD 里的版本（未提交的本地改动不参与选版本，保证重复回滚幂等）。
	baseVersion := cur.Version
	if headBody, herr := runGit(rootDir, "show", "HEAD:"+rel); herr == nil {
		if hu, perr := parseUnit([]byte(headBody), "HEAD:"+rel); perr == nil {
			baseVersion = hu.Version
		}
	}

	want := strings.TrimSpace(*to)
	var target Unit
	found := false
	for _, sha := range commits {
		body, serr := runGit(rootDir, "show", sha+":"+rel)
		if serr != nil {
			continue
		}
		u, perr := parseUnit([]byte(body), sha+":"+rel)
		if perr != nil {
			continue
		}
		if want != "" {
			if u.Version == want {
				target, found = u, true
				break
			}
			continue
		}
		if u.Version != baseVersion {
			target, found = u, true
			break
		}
	}
	if !found {
		if want != "" {
			if baseVersion == want {
				fmt.Printf("%s 已是版本 %s，无需回滚\n", id, want)
				return 0
			}
			return fail(fmt.Errorf("%s 的历史里没有版本 %s", id, want))
		}
		return fail(fmt.Errorf("%s 没有更早的不同版本可回滚", id))
	}
	if want != "" && target.Version == baseVersion {
		fmt.Printf("%s 已是版本 %s，无需回滚\n", id, target.Version)
		return 0
	}
	if *dry {
		fmt.Printf("将回滚 %s: %s -> %s\n", id, baseVersion, target.Version)
		return 0
	}
	if err := saveUnit(rootDir, target); err != nil {
		return fail(err)
	}
	fmt.Printf("已回滚 %s: %s -> %s\n", id, baseVersion, target.Version)

	syncArgs := []string{"--root", rootDir}
	if strings.TrimSpace(*cfgPath) != "" {
		syncArgs = append(syncArgs, "--config", *cfgPath)
	}
	if strings.TrimSpace(*dir) != "" {
		syncArgs = append(syncArgs, "--dir", *dir)
	}
	return cmdToolSync(syncArgs)
}
