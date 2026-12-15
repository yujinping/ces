package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// skills 的锁是一技能一文件：skills.lock.d/<name>.json。
// 并发改不同技能时文件互不相干，git 不会冲突；删除技能就是删文件。
const skillLockKind = "skill"

// skillLockFile 是磁盘上的单技能锁：kind 做类型判别，其余字段与 Entry 一一对应。
type skillLockFile struct {
	Kind string `json:"kind"`
	Entry
}

func skillLockDir(root string) string {
	return filepath.Join(root, skillLockDirName)
}

// loadSkillLock 读 <root>/skills.lock.d/*.json。目录不存在时返回空 lock。
func loadSkillLock(root string) (*Lock, error) {
	dir := skillLockDir(root)
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return &Lock{Version: lockVersion}, nil
		}
		return nil, err
	}
	l := &Lock{Version: lockVersion}
	seen := map[string]bool{}
	for _, ent := range ents {
		name := ent.Name()
		if ent.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		path := filepath.Join(dir, name)
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil, rerr
		}
		e, perr := parseSkillLockFile(b, path)
		if perr != nil {
			return nil, perr
		}
		if want := strings.TrimSuffix(name, ".json"); e.Name != want {
			return nil, fmt.Errorf("%s: name %q 与文件名不一致", path, e.Name)
		}
		if seen[e.Name] {
			return nil, fmt.Errorf("%s: 技能 %q 重复", path, e.Name)
		}
		seen[e.Name] = true
		l.Skills = append(l.Skills, e)
	}
	l.sort()
	if err := l.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", dir, err)
	}
	return l, nil
}

func parseSkillLockFile(b []byte, path string) (Entry, error) {
	var f skillLockFile
	if err := json.Unmarshal(b, &f); err != nil {
		return Entry{}, fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	if f.Kind != skillLockKind {
		return Entry{}, fmt.Errorf("%s: kind %q 不合法（应为 %s）", path, f.Kind, skillLockKind)
	}
	if err := validateEntry(f.Entry); err != nil {
		return Entry{}, fmt.Errorf("%s: %w", path, err)
	}
	return f.Entry, nil
}

// saveSkillLock 把内存里的 lock 写回目录：条目按名字排序写各自文件，
// 不在 lock 里的旧条目文件删掉（等价于原来的整文件重写）。
func saveSkillLock(root string, l *Lock) error {
	if err := l.validate(); err != nil {
		return err
	}
	dir := skillLockDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	l.sort()
	want := make(map[string]bool, len(l.Skills))
	for _, e := range l.Skills {
		want[e.Name] = true
		b, err := json.MarshalIndent(skillLockFile{Kind: skillLockKind, Entry: e}, "", "  ")
		if err != nil {
			return err
		}
		b = append(b, '\n')
		if err := writeFileAtomic(filepath.Join(dir, e.Name+".json"), b, 0o644); err != nil {
			return err
		}
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, ent := range ents {
		name := ent.Name()
		if ent.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		if id := strings.TrimSuffix(name, ".json"); !want[id] {
			if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}

// loadRemoteSkillLock 从远端 commit 读 skills.lock.d/*.json，拼成完整 lock。
func loadRemoteSkillLock(g *gitRunner, repo, commit, ref string) (*Lock, error) {
	files, err := g.listDir(repo, commit, skillLockDirName)
	if err != nil {
		return nil, err
	}
	l := &Lock{Version: lockVersion}
	seen := map[string]bool{}
	for _, f := range files {
		base := filepath.Base(f)
		if !strings.HasSuffix(base, ".json") || strings.HasPrefix(base, ".") {
			continue
		}
		b, serr := g.show(repo, commit, f)
		if serr != nil {
			return nil, serr
		}
		e, perr := parseSkillLockFile(b, repo+"@"+ref+":"+f)
		if perr != nil {
			return nil, perr
		}
		if want := strings.TrimSuffix(base, ".json"); e.Name != want {
			return nil, fmt.Errorf("%s@%s:%s: name %q 与文件名不一致", repo, ref, f, e.Name)
		}
		if seen[e.Name] {
			return nil, fmt.Errorf("%s@%s:%s: 技能 %q 重复", repo, ref, f, e.Name)
		}
		seen[e.Name] = true
		l.Skills = append(l.Skills, e)
	}
	l.sort()
	if err := l.validate(); err != nil {
		return nil, err
	}
	return l, nil
}

// writeFileAtomic 以临时文件 + rename 原子写文件。
func writeFileAtomic(path string, b []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
