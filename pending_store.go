package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

type pendingStage string

const (
	pendingApplying  pendingStage = "applying"
	pendingInstalled pendingStage = "installed"
)

// pendingPublication 是本机已完成安装、但尚未被集合仓库确认的版本。
// 它故意不放在仓库缓存或临时 worktree 里：那些目录可以被清理。
type pendingPublication struct {
	ID         string       `json:"id"`
	Repository string       `json:"repository"`
	Ref        string       `json:"ref"`
	BaseCommit string       `json:"base_commit"`
	Stage      pendingStage `json:"stage"`
	CreatedAt  string       `json:"created_at"`
	Attempts   int          `json:"attempts,omitempty"`
	LastError  string       `json:"last_error,omitempty"`
	Conflict   bool         `json:"conflict,omitempty"`
	Unit       Unit         `json:"unit"`
	InstallDir string       `json:"install_dir,omitempty"`
	Executable string       `json:"executable,omitempty"`
	From       string       `json:"from,omitempty"`
}

type pendingStore struct {
	root string
}

func cesStateDir() string {
	if dir := strings.TrimSpace(os.Getenv("CES_STATE")); dir != "" {
		return expandHome(dir)
	}
	if runtime.GOOS != "windows" {
		if dir := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); dir != "" {
			return filepath.Join(expandHome(dir), "ces")
		}
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, ".local", "state", "ces")
		}
	}
	if base, err := os.UserConfigDir(); err == nil {
		return filepath.Join(base, "ces", "state")
	}
	return filepath.Join(os.TempDir(), "ces-state")
}

func newPendingStore() (*pendingStore, error) {
	root := filepath.Join(cesStateDir(), "pending")
	return &pendingStore{root: root}, nil
}

func (s *pendingStore) path(repo, ref, id string) string {
	sum := sha256.Sum256([]byte(normalizeRepositoryURL(repo) + "\x00" + ref + "\x00" + id))
	return filepath.Join(s.root, hex.EncodeToString(sum[:16])+".json")
}

func (s *pendingStore) Save(rec pendingPublication) error {
	if !nameRe.MatchString(rec.ID) || strings.TrimSpace(rec.Repository) == "" || strings.TrimSpace(rec.Ref) == "" {
		return fmt.Errorf("待发布记录缺少 id、repository 或 ref")
	}
	if rec.Stage == "" {
		rec.Stage = pendingApplying
	}
	if rec.CreatedAt == "" {
		rec.CreatedAt = nowUTC()
	}
	body, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.root, 0o700); err != nil {
		return fmt.Errorf("创建待发布状态目录 %s 失败: %w", s.root, err)
	}
	return writeFileAtomic(s.path(rec.Repository, rec.Ref, rec.ID), append(body, '\n'), 0o600)
}

func (s *pendingStore) Get(repo, ref, id string) (pendingPublication, bool, error) {
	body, err := os.ReadFile(s.path(repo, ref, id))
	if err != nil {
		if os.IsNotExist(err) {
			return pendingPublication{}, false, nil
		}
		return pendingPublication{}, false, err
	}
	var rec pendingPublication
	if err := json.Unmarshal(body, &rec); err != nil {
		return pendingPublication{}, false, fmt.Errorf("解析待发布记录失败: %w", err)
	}
	return rec, true, nil
}

func (s *pendingStore) List() ([]pendingPublication, error) {
	entries, err := os.ReadDir(s.root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var records []pendingPublication
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		body, err := os.ReadFile(filepath.Join(s.root, entry.Name()))
		if err != nil {
			return nil, err
		}
		var rec pendingPublication
		if err := json.Unmarshal(body, &rec); err != nil {
			return nil, fmt.Errorf("解析待发布记录 %s 失败: %w", entry.Name(), err)
		}
		records = append(records, rec)
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].Repository != records[j].Repository {
			return records[i].Repository < records[j].Repository
		}
		if records[i].Ref != records[j].Ref {
			return records[i].Ref < records[j].Ref
		}
		return records[i].ID < records[j].ID
	})
	return records, nil
}

func (s *pendingStore) Remove(repo, ref, id string) error {
	err := os.Remove(s.path(repo, ref, id))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
