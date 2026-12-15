package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// toolsManifest 记录"本机由 tools sync 装过哪些工具"，只供 --prune 安全删除用。
// 放在安装目录里（.tools-manifest.json），不入库。
const toolsManifestFileName = ".tools-manifest.json"

type toolsManifest struct {
	Version   int               `json:"version"`
	Tools     map[string]string `json:"tools"` // id -> 安装的绝对路径
	UpdatedAt string            `json:"updated_at,omitempty"`
}

func toolsManifestPath(dir string) string {
	return filepath.Join(dir, toolsManifestFileName)
}

func readToolsManifest(dir string) (*toolsManifest, bool, error) {
	b, err := os.ReadFile(toolsManifestPath(dir))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	var m toolsManifest
	if uerr := json.Unmarshal(b, &m); uerr != nil {
		return nil, false, uerr
	}
	if m.Tools == nil {
		m.Tools = map[string]string{}
	}
	return &m, true, nil
}

func writeToolsManifest(dir string, m *toolsManifest) error {
	m.Version = 1
	m.UpdatedAt = nowUTC()
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return writeFileAtomic(toolsManifestPath(dir), b, 0o644)
}
