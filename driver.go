package main

import "fmt"

// Probe 是一个 Unit 在本机的现状。只读探测，不下结论。
type Probe struct {
	Installed bool
	Version   string
	Path      string // 真实路径（解析软链后）
	Manager   string // 实际是谁在管：release/npm/brew/self/skill/unknown
	Owner     string
	Writable  bool
}

// Plan 是 desired vs actual 的差异。
type Plan struct {
	Action string // install | upgrade | downgrade | skip | blocked
	From   string
	To     string
	Reason string // blocked 时给人看的原因与建议命令
}

// Plan.Action 的取值。
const (
	ActionInstall   = "install"
	ActionUpgrade   = "upgrade"
	ActionDowngrade = "downgrade"
	ActionSkip      = "skip"
	ActionBlocked   = "blocked"
)

// ApplyOpts 是执行参数。
type ApplyOpts struct {
	DryRun bool
	Backup bool
	Force  bool
}

// Driver 是一种来源/管理器的实现。核心只做：期望 vs 实际 → plan → apply → verify。
type Driver interface {
	Probe(u Unit) (Probe, error)               // 只读，不下载
	Resolve(u Unit, want string) (Unit, error) // 补全 version + 当前平台 artifact
	Plan(u Unit, p Probe) (Plan, error)
	Apply(u Unit, pl Plan, opt ApplyOpts) error // 下载/校验/安装/切换/失败回滚
	Verify(u Unit) error                        // 版本 + 健康检查
}

// Preparer 是需要在同步前准备目标位置的 driver（技能：安装根必须是真实目录）。
type Preparer interface {
	Prepare() (converted bool, err error)
}

// drivers 是注册表：按 kind 取表，表内按 Unit.Manager 取实现。
// 阶段 0 只注册 skill；tool 从阶段 1 起按 manager 注册 release/npm/brew/self。
var drivers = map[string]map[string]Driver{}

func registerDriver(kind, manager string, d Driver) {
	table := drivers[kind]
	if table == nil {
		table = map[string]Driver{}
		drivers[kind] = table
	}
	table[manager] = d
}

func driverFor(kind, manager string) (Driver, error) {
	if d, ok := drivers[kind][manager]; ok {
		return d, nil
	}
	return nil, fmt.Errorf("没有为 kind=%s manager=%s 注册 driver", kind, manager)
}
