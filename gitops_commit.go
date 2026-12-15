package main

import (
	"fmt"
	"path"
	"strings"
)

// gitCommitPaths 只 stage 指定路径并提交，避免把工作区其它改动带进提交。
func gitCommitPaths(dir string, paths []string, msg string) error {
	if len(paths) == 0 {
		return nil
	}
	args := append([]string{"add", "--"}, paths...)
	if _, err := runGit(dir, args...); err != nil {
		return err
	}
	out, err := runGit(dir, "diff", "--cached", "--name-only")
	if err != nil {
		return err
	}
	if strings.TrimSpace(out) == "" {
		return nil // 没有变化，不制造空提交
	}
	commitArgs := append(gitIdentityArgs(), "commit", "-q", "-m", msg)
	_, err = runGit(dir, commitArgs...)
	return err
}

// rebasePullAndPush 拉远端（rebase + autostash）后推送；冲突时只对 tools.lock.d/ 做语义合并。
func rebasePullAndPush(dir string) error {
	if err := pullRebase(dir); err != nil {
		return err
	}
	return gitPush(dir)
}

func pullRebase(dir string) error {
	if _, err := runGit(dir, "pull", "--rebase", "--autostash"); err != nil {
		// 看看是不是 tools 锁冲突；是就语义合并后继续
		conflicts, cerr := conflictedFiles(dir)
		if cerr != nil || len(conflicts) == 0 {
			return err
		}
		for _, f := range conflicts {
			if !strings.HasPrefix(f, toolsDirName+"/") {
				_, _ = runGit(dir, "rebase", "--abort")
				return fmt.Errorf("rebase 冲突涉及非 tools 锁文件 %s，已中止；请手动处理", f)
			}
		}
		for _, f := range conflicts {
			if merr := mergeToolLockConflict(dir, f); merr != nil {
				_, _ = runGit(dir, "rebase", "--abort")
				return merr
			}
		}
		if _, cerr := runGit(dir, "-c", "core.editor=true", "rebase", "--continue"); cerr != nil {
			_, _ = runGit(dir, "rebase", "--abort")
			return fmt.Errorf("tools 锁语义合并后 rebase --continue 失败: %v", cerr)
		}
		// 在提交信息里留痕 merged-by
		if msg, merr := runGit(dir, "log", "-1", "--format=%B"); merr == nil {
			if !strings.Contains(msg, "merged-by:") {
				amendArgs := append(gitIdentityArgs(), "commit", "--amend", "-q", "-m", strings.TrimSpace(msg)+"\nmerged-by: "+machineTag())
				_, _ = runGit(dir, amendArgs...)
			}
		}
	}
	return nil
}

func gitPush(dir string) error {
	_, err := runGit(dir, "push")
	return err
}

func conflictedFiles(dir string) ([]string, error) {
	out, err := runGit(dir, "diff", "--name-only", "--diff-filter=U")
	if err != nil {
		return nil, err
	}
	return nonEmptyLines(out), nil
}

// mergeToolLockConflict 对 tools.lock.d/<id>.json 的冲突做语义合并：
// 版本号取较高者，artifacts 取并集（同平台以版本高者为准）。
func mergeToolLockConflict(dir, file string) error {
	ours, oerr := runGit(dir, "show", ":2:"+file)
	if oerr != nil {
		return fmt.Errorf("读取冲突基版本 %s 失败: %v", file, oerr)
	}
	theirs, terr := runGit(dir, "show", ":3:"+file)
	if terr != nil {
		return fmt.Errorf("读取冲突来版本 %s 失败: %v", file, terr)
	}
	u1, err1 := parseUnit([]byte(ours), file+" (ours)")
	u2, err2 := parseUnit([]byte(theirs), file+" (theirs)")
	if err1 != nil || err2 != nil {
		return fmt.Errorf("解析冲突的 %s 失败: %v / %v", file, err1, err2)
	}
	merged := mergeUnitsSemantically(u1, u2)
	if err := saveUnit(dir, merged); err != nil {
		return err
	}
	_, err := runGit(dir, "add", "--", file)
	return err
}

// mergeUnitsSemantically: 版本高者胜；artifacts 并集，同平台听版本高者的。
func mergeUnitsSemantically(a, b Unit) Unit {
	high, low := a, b
	if compareVersion(a.Version, b.Version) < 0 {
		high, low = b, a
	}
	merged := high
	merged.Artifacts = map[string]Artifact{}
	for k, v := range low.Artifacts {
		merged.Artifacts[k] = v
	}
	for k, v := range high.Artifacts {
		merged.Artifacts[k] = v
	}
	if merged.UpdatedBy == "" {
		merged.UpdatedBy = machineTag()
	}
	merged.UpdatedAt = nowUTC()
	return merged
}

// machineTag 给 merged-by 与 updated_by 用；能从 git 配置取不到就用主机名。
func machineTag() string {
	if h, err := hostnameSafe(); err == nil && h != "" {
		return h
	}
	return "unknown"
}

func hostnameSafe() (string, error) {
	cfg, _, err := loadUserConfig("")
	if err == nil && cfg.Machine.Name != "" {
		return cfg.Machine.Name, nil
	}
	return osHostname()
}

// toolLockRelPath 是 tools.lock.d/<id>.json 相对仓库根的路径。
func toolLockRelPath(id string) string {
	return path.Join(toolsDirName, id+".json")
}
