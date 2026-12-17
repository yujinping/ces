package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var errRepositoryConflict = errors.New("集合仓库目标文件已被其他机器修改")

// repositoryTarget 是集合仓库的权威身份。workspace 路径不属于这个身份。
type repositoryTarget struct {
	Repo string
	Ref  string
}

func repositoryTargetFor(cfg config, repoOverride, refOverride, cfgPath string) (repositoryTarget, error) {
	repo := strings.TrimSpace(repoOverride)
	if repo == "" {
		repo = cfg.repositoryRepo()
	}
	if repo == "" {
		return repositoryTarget{}, fmt.Errorf("未配置集合仓库：在 %s 写 [repository].repo，或使用 --repository URL", cfgPath)
	}
	ref := strings.TrimSpace(refOverride)
	if ref == "" {
		ref = cfg.repositoryRef()
	}
	if ref == "" {
		ref = "main"
	}
	return repositoryTarget{Repo: expandHome(repo), Ref: ref}, nil
}

type repositoryManager struct {
	reposDir     string
	worktreesDir string
	locksDir     string
}

type repositorySnapshot struct {
	manager *repositoryManager
	target  repositoryTarget
	bareDir string
	commit  string
}

func newRepositoryManager() (*repositoryManager, error) {
	root := cesCacheDir()
	m := &repositoryManager{
		reposDir:     filepath.Join(root, "repositories"),
		worktreesDir: filepath.Join(root, "worktrees"),
		locksDir:     filepath.Join(root, "repository-locks"),
	}
	for _, dir := range []string{m.reposDir, m.worktreesDir, m.locksDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("创建仓库缓存 %s 失败: %w", dir, err)
		}
	}
	return m, nil
}

func normalizeRepositoryURL(repo string) string {
	repo = strings.TrimSpace(expandHome(repo))
	u, err := url.Parse(repo)
	if err == nil && u.Scheme != "" && (u.Host != "" || u.Scheme == "file") {
		u.Scheme = strings.ToLower(u.Scheme)
		u.Host = strings.ToLower(u.Host)
		if u.Path != "/" {
			u.Path = strings.TrimRight(u.Path, "/")
		}
		return u.String()
	}
	if strings.Contains(repo, "://") {
		return strings.TrimRight(repo, "/")
	}
	if repositoryLooksLikeSCP(repo) {
		colon := strings.IndexByte(repo, ':')
		prefix, suffix := repo[:colon], repo[colon:]
		hostStart := strings.LastIndexByte(prefix, '@') + 1
		prefix = prefix[:hostStart] + strings.ToLower(prefix[hostStart:])
		return prefix + suffix
	}
	if abs, err := filepath.Abs(repo); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(repo)
}

func repositoryLooksLikeSCP(s string) bool {
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, ".") {
		return false
	}
	colon := strings.IndexByte(s, ':')
	slash := strings.IndexByte(s, '/')
	return colon > 0 && (slash < 0 || colon < slash)
}

func (m *repositoryManager) repositoryID(repo string) string {
	sum := sha256.Sum256([]byte(normalizeRepositoryURL(repo)))
	return hex.EncodeToString(sum[:8])
}

func (m *repositoryManager) bareDir(repo string) string {
	return filepath.Join(m.reposDir, m.repositoryID(repo)+".git")
}

func (m *repositoryManager) withRepositoryLock(target repositoryTarget, fn func() error) error {
	path := filepath.Join(m.locksDir, m.repositoryID(target.Repo)+".lock")
	release, err := lockProcessFile(path)
	if err != nil {
		return fmt.Errorf("锁定集合仓库 %s 失败: %w", target.Repo, err)
	}
	defer release()
	return fn()
}

func (m *repositoryManager) ensureBareLocked(target repositoryTarget) (string, error) {
	dir := m.bareDir(target.Repo)
	if isDir(filepath.Join(dir, "objects")) && isFile(filepath.Join(dir, "HEAD")) {
		return dir, nil
	}
	tmp, err := os.MkdirTemp(m.reposDir, ".clone-")
	if err != nil {
		return "", err
	}
	_ = os.Remove(tmp)
	if _, err := runGit("", "clone", "--bare", "--quiet", target.Repo, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return "", fmt.Errorf("克隆集合仓库 %s 失败: %w", target.Repo, err)
	}
	if err := os.Rename(tmp, dir); err != nil {
		_ = os.RemoveAll(tmp)
		if !isDir(filepath.Join(dir, "objects")) {
			return "", fmt.Errorf("保存集合仓库缓存 %s 失败: %w", dir, err)
		}
	}
	return dir, nil
}

func (m *repositoryManager) fetchLocked(target repositoryTarget) (string, string, error) {
	bareDir, err := m.ensureBareLocked(target)
	if err != nil {
		return "", "", err
	}
	if isHex40(target.Ref) {
		if _, err := runGit(bareDir, "cat-file", "-e", target.Ref+"^{commit}"); err == nil {
			return bareDir, target.Ref, nil
		}
	}
	if _, err := runGit(bareDir, "fetch", "--quiet", "origin", target.Ref); err != nil {
		return "", "", fmt.Errorf("拉取集合仓库 %s@%s 失败: %w", target.Repo, target.Ref, err)
	}
	commit, err := runGit(bareDir, "rev-parse", "--verify", "FETCH_HEAD^{commit}")
	if err != nil {
		return "", "", fmt.Errorf("%s 中找不到可用的 ref %q: %w", target.Repo, target.Ref, err)
	}
	return bareDir, commit, nil
}

func (m *repositoryManager) Snapshot(target repositoryTarget) (*repositorySnapshot, error) {
	if strings.TrimSpace(target.Ref) == "" {
		target.Ref = "main"
	}
	var bareDir, commit string
	err := m.withRepositoryLock(target, func() error {
		var err error
		bareDir, commit, err = m.fetchLocked(target)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &repositorySnapshot{manager: m, target: target, bareDir: bareDir, commit: commit}, nil
}

func (s *repositorySnapshot) Commit() string { return s.commit }

func runGitBytes(dir string, args ...string) ([]byte, error) {
	out, err := runGitOutput(dir, args...)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (s *repositorySnapshot) ReadFile(rel string) ([]byte, bool, error) {
	rel = filepath.ToSlash(rel)
	spec := s.commit + ":" + rel
	if _, err := runGit(s.bareDir, "cat-file", "-e", spec); err != nil {
		return nil, false, nil
	}
	body, err := runGitBytes(s.bareDir, "show", spec)
	if err != nil {
		return nil, false, fmt.Errorf("读取集合仓库 %s:%s 失败: %w", shortSHA(s.commit), rel, err)
	}
	return body, true, nil
}

func (s *repositorySnapshot) ListDir(dirPath string) ([]string, error) {
	out, err := runGit(s.bareDir, "ls-tree", "-r", "--name-only", s.commit, "--", dirPath)
	if err != nil {
		return nil, fmt.Errorf("列出集合仓库 %s:%s 失败: %w", shortSHA(s.commit), dirPath, err)
	}
	files := nonEmptyLines(out)
	sort.Strings(files)
	return files, nil
}

func (s *repositorySnapshot) FileHistory(rel string) ([]string, error) {
	rel = filepath.ToSlash(rel)
	out, err := runGit(s.bareDir, "log", "--format=%H", s.commit, "--", rel)
	if err != nil {
		return nil, fmt.Errorf("读取集合仓库 %s:%s 的历史失败: %w", shortSHA(s.commit), rel, err)
	}
	return nonEmptyLines(out), nil
}

func (s *repositorySnapshot) LoadTools() ([]Unit, error) {
	files, err := s.ListDir(toolsDirName)
	if err != nil {
		return nil, err
	}
	var units []Unit
	for _, file := range files {
		if filepath.Dir(file) != toolsDirName || !strings.HasSuffix(file, ".json") {
			continue
		}
		body, ok, rerr := s.ReadFile(file)
		if rerr != nil {
			return nil, rerr
		}
		if !ok {
			continue
		}
		u, perr := parseUnit(body, file)
		if perr != nil {
			return nil, perr
		}
		units = append(units, u)
	}
	return units, nil
}

func (s *repositorySnapshot) LoadConfig() (config, error) {
	body, ok, err := s.ReadFile(configRelPath)
	if err != nil {
		return config{}, err
	}
	if !ok {
		cfg := defaultConfig()
		cfg.normalize()
		return cfg, nil
	}
	return decodeConfig(body, s.target.Repo+"@"+s.commit+":"+configRelPath)
}

func (m *repositoryManager) ValidateWritable(target repositoryTarget) error {
	if strings.TrimSpace(target.Ref) == "" {
		target.Ref = "main"
	}
	if _, err := runGit("", "check-ref-format", "--branch", target.Ref); err != nil {
		return fmt.Errorf("集合仓库 ref %q 不是可写分支: %w", target.Ref, err)
	}
	if _, err := runGit("", "ls-remote", "--exit-code", "--heads", target.Repo, target.Ref); err != nil {
		return fmt.Errorf("集合仓库 %s 中没有可写分支 %q: %w", target.Repo, target.Ref, err)
	}
	return nil
}

func (m *repositoryManager) PublishFile(target repositoryTarget, baseCommit, rel string, desired []byte, equivalent func([]byte) bool, msg string) (bool, error) {
	if strings.TrimSpace(target.Ref) == "" {
		target.Ref = "main"
	}
	if equivalent == nil {
		equivalent = func(got []byte) bool { return string(got) == string(desired) }
	}
	var already bool
	err := m.withRepositoryLock(target, func() error {
		for attempt := 0; attempt < 3; attempt++ {
			bareDir, latest, err := m.fetchLocked(target)
			if err != nil {
				return err
			}
			base, baseOK, err := readCommitFile(bareDir, baseCommit, rel)
			if err != nil {
				return err
			}
			current, currentOK, err := readCommitFile(bareDir, latest, rel)
			if err != nil {
				return err
			}
			if currentOK && equivalent(current) {
				already = true
				return nil
			}
			if baseOK != currentOK || (baseOK && string(base) != string(current)) {
				kept, keepErr := m.retainConflictWorktreeLocked(bareDir, latest, rel, desired)
				if keepErr != nil {
					return fmt.Errorf("%w: %s（保留冲突副本失败: %v）", errRepositoryConflict, rel, keepErr)
				}
				return fmt.Errorf("%w: %s（冲突副本: %s）", errRepositoryConflict, rel, kept)
			}
			if currentOK && string(current) == string(desired) {
				already = true
				return nil
			}
			worktree, err := m.addWorktreeLocked(bareDir, latest)
			if err != nil {
				return err
			}
			cleanup := func() { _ = m.removeWorktreeLocked(bareDir, worktree) }
			commitErr := func() error {
				if err := writeRepositoryFile(worktree, rel, desired); err != nil {
					return err
				}
				if err := gitCommitPaths(worktree, []string{rel}, msg); err != nil {
					return err
				}
				_, err := runGit(worktree, "push", "origin", "HEAD:refs/heads/"+target.Ref)
				return err
			}()
			cleanup()
			if commitErr == nil {
				return nil
			}
			_, newLatest, ferr := m.fetchLocked(target)
			if ferr == nil && newLatest != latest {
				continue
			}
			return fmt.Errorf("发布集合仓库 %s@%s 失败: %w", target.Repo, target.Ref, commitErr)
		}
		return fmt.Errorf("发布集合仓库 %s@%s 失败：ref 持续前进，稍后重试", target.Repo, target.Ref)
	})
	return already, err
}

func (m *repositoryManager) retainConflictWorktreeLocked(bareDir, commit, rel string, desired []byte) (string, error) {
	worktree, err := m.addWorktreeLocked(bareDir, commit)
	if err != nil {
		return "", err
	}
	if err := writeRepositoryFile(worktree, rel, desired); err != nil {
		_ = m.removeWorktreeLocked(bareDir, worktree)
		return "", err
	}
	return worktree, nil
}

func readCommitFile(bareDir, commit, rel string) ([]byte, bool, error) {
	spec := commit + ":" + filepath.ToSlash(rel)
	if _, err := runGit(bareDir, "cat-file", "-e", spec); err != nil {
		return nil, false, nil
	}
	body, err := runGitBytes(bareDir, "show", spec)
	if err != nil {
		return nil, false, err
	}
	return body, true, nil
}

func (m *repositoryManager) addWorktreeLocked(bareDir, commit string) (string, error) {
	parent := filepath.Join(m.worktreesDir, filepath.Base(bareDir))
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(parent, "op-")
	if err != nil {
		return "", err
	}
	if err := os.Remove(dir); err != nil {
		return "", err
	}
	if _, err := runGit(bareDir, "worktree", "add", "--detach", "--quiet", dir, commit); err != nil {
		return "", fmt.Errorf("创建集合仓库临时工作树失败: %w", err)
	}
	return dir, nil
}

func (m *repositoryManager) removeWorktreeLocked(bareDir, dir string) error {
	_, err := runGit(bareDir, "worktree", "remove", "--force", dir)
	if err != nil {
		_ = os.RemoveAll(dir)
		_, _ = runGit(bareDir, "worktree", "prune")
	}
	return err
}

func writeRepositoryFile(root, rel string, body []byte) error {
	clean := filepath.Clean(filepath.FromSlash(rel))
	if clean == "." || filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return fmt.Errorf("集合仓库写入路径 %q 不合法", rel)
	}
	cur := root
	parts := strings.Split(clean, string(filepath.Separator))
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if os.IsNotExist(err) {
			if i == len(parts)-1 {
				return os.WriteFile(cur, body, 0o644)
			}
			if err := os.Mkdir(cur, 0o755); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("集合仓库路径 %q 包含软链，拒绝写入", rel)
		}
		if i == len(parts)-1 {
			if !fi.Mode().IsRegular() {
				return fmt.Errorf("集合仓库目标 %q 不是普通文件", rel)
			}
			return os.WriteFile(cur, body, 0o644)
		}
		if !fi.IsDir() {
			return fmt.Errorf("集合仓库路径 %q 的父级不是目录", rel)
		}
	}
	return fmt.Errorf("无法写入集合仓库路径 %q", rel)
}
