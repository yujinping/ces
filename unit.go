package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// toolsDirName 是仓库里存放工具锁的目录：一工具一文件 tools.lock.d/<id>.json。
// 仓库里的 tools/ 留给用户自己放东西，不与 lock 抢目录。
const toolsDirName = "tools.lock.d"

// Unit 是"被同步对象"的统一信封。见 docs/spec-tools.md §2。
// 阶段 0 只有技能在运行期借这个结构走 Driver；tool 从阶段 1 起落盘。
type Unit struct {
	Kind      string              `json:"kind"`
	ID        string              `json:"id"`
	Manager   string              `json:"manager"`
	Source    Source              `json:"source"`
	Version   string              `json:"version"`
	Artifacts map[string]Artifact `json:"artifacts,omitempty"`
	Install   InstallSpec         `json:"install"`
	VerifyCmd string              `json:"verify,omitempty"`
	// SelfUpdateCmd 是 manager=self 时调用的官方自更新命令（如 "uv self update"）。
	SelfUpdateCmd string   `json:"self_update_cmd,omitempty"`
	Machines      []string `json:"machines,omitempty"`
	UpdatedBy     string   `json:"updated_by,omitempty"`
	UpdatedAt     string   `json:"updated_at,omitempty"`
}

// Source 是解析器需要的定位信息；字段按 manager 取用。
type Source struct {
	Repo    string `json:"repo,omitempty"`    // release：owner/name
	Tag     string `json:"tag,omitempty"`     // release：tag 模板（$VERSION 等）
	Asset   string `json:"asset,omitempty"`   // release：资产名模板
	Sums    string `json:"sums,omitempty"`    // release：校验和文件名
	Package string `json:"package,omitempty"` // npm：包名
	Formula string `json:"formula,omitempty"` // brew：formula
}

// Artifact 是某平台（os-arch）的产物名与校验和。
type Artifact struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

// InstallSpec 是安装位置：命令名与安装目录（dir 省略时用 [tools].dir）。
type InstallSpec struct {
	Cmd string `json:"cmd,omitempty"`
	Dir string `json:"dir,omitempty"`
}

var (
	semverRe   = regexp.MustCompile(`^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)
	sha256Re   = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	platformRe = regexp.MustCompile(`^[a-z0-9]+-[a-z0-9]+$`)
)

// toolManagers 是本版支持的 tool 来源/管理器。
var toolManagers = map[string]bool{"release": true, "npm": true, "brew": true, "self": true}

func toolsDir(root string) string { return filepath.Join(root, toolsDirName) }

func unitPath(root, id string) string { return filepath.Join(toolsDir(root), id+".json") }

// loadToolsDir 读 <root>/tools/*.json。目录不存在时返回空列表，不报错（兼容无 tools 的仓库）。
func loadToolsDir(root string) ([]Unit, error) {
	dir := toolsDir(root)
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	units := make([]Unit, 0, len(ents))
	seen := make(map[string]bool, len(ents))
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
		u, uerr := parseUnit(b, path)
		if uerr != nil {
			return nil, uerr
		}
		if want := strings.TrimSuffix(name, ".json"); u.ID != want {
			return nil, fmt.Errorf("%s: id %q 与文件名不一致", path, u.ID)
		}
		if seen[u.ID] {
			return nil, fmt.Errorf("%s: 工具 %q 重复", path, u.ID)
		}
		seen[u.ID] = true
		units = append(units, u)
	}
	sort.Slice(units, func(i, j int) bool { return units[i].ID < units[j].ID })
	return units, nil
}

func parseUnit(b []byte, path string) (Unit, error) {
	var u Unit
	if err := json.Unmarshal(b, &u); err != nil {
		return Unit{}, fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	if err := validateUnit(u); err != nil {
		return Unit{}, fmt.Errorf("%s: %w", path, err)
	}
	return u, nil
}

// saveUnit 以临时文件 + rename 原子写 <root>/tools/<id>.json。
func saveUnit(root string, u Unit) error {
	b, err := marshalUnit(u)
	if err != nil {
		return err
	}
	dir := toolsDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := unitPath(root, u.ID)
	tmp, err := os.CreateTemp(dir, ".tools-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, werr := tmp.Write(b); werr != nil {
		tmp.Close()
		return werr
	}
	if cerr := tmp.Close(); cerr != nil {
		return cerr
	}
	if cerr := os.Chmod(tmpName, 0o644); cerr != nil {
		return cerr
	}
	return os.Rename(tmpName, path)
}

func marshalUnit(u Unit) ([]byte, error) {
	if err := validateUnit(u); err != nil {
		return nil, err
	}
	b, err := json.MarshalIndent(u, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func sameUnitContent(a, b Unit) bool {
	a.UpdatedBy, a.UpdatedAt = "", ""
	b.UpdatedBy, b.UpdatedAt = "", ""
	ab, aerr := json.Marshal(a)
	bb, berr := json.Marshal(b)
	return aerr == nil && berr == nil && string(ab) == string(bb)
}

// validateUnit 按 spec §6 校验：不合法 fail-closed，不猜、不修。
func validateUnit(u Unit) error {
	if u.Kind != "tool" {
		return fmt.Errorf("kind %q 不合法（本版只支持 tool）", u.Kind)
	}
	if !nameRe.MatchString(u.ID) {
		return fmt.Errorf("id %q 不合法（小写字母、数字、连字符）", u.ID)
	}
	if !toolManagers[u.Manager] {
		return fmt.Errorf("%s: manager %q 不合法（release / npm / brew / self）", u.ID, u.Manager)
	}
	if !semverRe.MatchString(u.Version) {
		return fmt.Errorf("%s: version %q 不是 semver", u.ID, u.Version)
	}
	for plat, a := range u.Artifacts {
		if !platformRe.MatchString(plat) {
			return fmt.Errorf("%s: artifacts 键 %q 不是 os-arch", u.ID, plat)
		}
		if a.Name == "" {
			return fmt.Errorf("%s: artifacts[%s].name 为空", u.ID, plat)
		}
		if !sha256Re.MatchString(a.SHA256) {
			return fmt.Errorf("%s: artifacts[%s].sha256 不是 64 位 hex", u.ID, plat)
		}
	}
	if u.Install.Cmd == "" {
		return fmt.Errorf("%s: install.cmd 为空", u.ID)
	}
	switch u.Manager {
	case "release":
		if u.Source.Repo == "" {
			return fmt.Errorf("%s: release 需要 source.repo", u.ID)
		}
	case "npm":
		if u.Source.Package == "" {
			return fmt.Errorf("%s: npm 需要 source.package", u.ID)
		}
	case "brew":
		if u.Source.Formula == "" {
			return fmt.Errorf("%s: brew 需要 source.formula", u.ID)
		}
	case "self":
		if u.SelfUpdateCmd == "" {
			return fmt.Errorf("%s: self 需要 self_update_cmd", u.ID)
		}
	}
	for _, m := range u.Machines {
		if strings.TrimSpace(m) == "" {
			return fmt.Errorf("%s: machines 含空项", u.ID)
		}
	}
	return nil
}
