package main

import (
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

// toolLockRelPath 是 tools.lock.d/<id>.json 相对仓库根的路径。
func toolLockRelPath(id string) string {
	return path.Join(toolsDirName, id+".json")
}
