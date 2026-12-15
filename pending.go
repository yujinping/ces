package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// pendingPush 记录"锁已本地提交、但 push 失败"的工具，等下次 sync/upgrade 重放。
// 存在仓库的 .git/skillctl-pending/ 下：属于本机状态，不进工作区、不用 gitignore。
type pendingPush struct {
	ID        string `json:"id"`
	CreatedAt string `json:"created_at"`
	Attempts  int    `json:"attempts,omitempty"`
}

func pendingDir(repoRoot string) (string, error) {
	out, err := runGit(repoRoot, "rev-parse", "--git-dir")
	if err != nil {
		return "", fmt.Errorf("找不到 git 目录: %v", err)
	}
	gitDir := strings.TrimSpace(out)
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(repoRoot, gitDir)
	}
	return filepath.Join(gitDir, "skillctl-pending"), nil
}

func writePending(repoRoot string, p pendingPush) error {
	dir, err := pendingDir(repoRoot)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	p.CreatedAt = nowUTC()
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, p.ID+".json"), append(b, '\n'), 0o644)
}

func listPending(repoRoot string) ([]pendingPush, error) {
	dir, err := pendingDir(repoRoot)
	if err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []pendingPush
	for _, ent := range ents {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		b, rerr := os.ReadFile(filepath.Join(dir, ent.Name()))
		if rerr != nil {
			return nil, rerr
		}
		var p pendingPush
		if uerr := json.Unmarshal(b, &p); uerr != nil {
			continue
		}
		if p.ID == "" {
			p.ID = strings.TrimSuffix(ent.Name(), ".json")
		}
		out = append(out, p)
	}
	return out, nil
}

func removePending(repoRoot, id string) error {
	dir, err := pendingDir(repoRoot)
	if err != nil {
		return err
	}
	err = os.Remove(filepath.Join(dir, id+".json"))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// flushPending 尝试把上次 push 失败的提交推上去；成功即清掉记录。
// 失败不刷屏：留一行提示，等下次再试。
func flushPending(repoRoot string, quiet bool) {
	list, err := listPending(repoRoot)
	if err != nil || len(list) == 0 {
		return
	}
	for _, p := range list {
		if err := rebasePullAndPush(repoRoot); err != nil {
			p.Attempts++
			_ = writePending(repoRoot, p)
			if !quiet {
				fmt.Fprintf(os.Stderr, "提示: 上次 %s 的提交还没推上去（%v），下次再试\n", p.ID, err)
			}
			return
		}
		_ = removePending(repoRoot, p.ID)
		if !quiet {
			fmt.Printf("%s: 上次挂起的提交已推送\n", p.ID)
		}
	}
}
