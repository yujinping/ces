# ces CLI 同步客户端实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 把根目录的旧客户端收敛为 `ces-cli/` 下只负责同步的 agent：读取最小配置、向服务端取得期望状态、在本机安全安装或阻止、回报结果，并在需要时自更新。

**Architecture:** `ces-cli` 是薄命令层；`internal/protocol` 只放客户端和服务端共享的版本化 JSON DTO；其余客户端能力以可注入依赖的小包拆分。服务端期望状态是唯一目标来源，本地状态只保存安装标识、上次摘要和恢复信息。所有外部命令都使用 argv，不经过 shell；所有安装先校验、再原子替换、验证失败则恢复。

本计划冻结的 `internal/protocol` 也是服务端实现合同。`dry_run=true` 的只读规划语义、client update 回报和版本校验必须由服务端任务按同一 DTO 实现；两边不能各自定义字段。

**Tech Stack:** Go 1.26，现有 `github.com/BurntSushi/toml`，标准库 `net/http`、`os/exec`、`crypto/sha256`、`archive/tar`、`archive/zip`；`httptest` 和注入的 fake 作单元/集成测试。v1 先实现 macOS/Linux 的本机锁和替换，Windows 明确返回“不支持本机同步”，不得在锁失效时继续执行。

**Spec:** `docs/superpowers/spec/20261217-cli-sync-agent.md`

**Global Constraints:**

- 遵循 SDD + TDD：每个任务先写会失败的测试，再写最小实现。不得先实现产品代码再补测试。
- 产品客户端 Go 文件只放 `ces-cli/`；跨端 DTO 只放 `internal/protocol/`。不要在根目录或 `ces-cli/internal/protocol` 再建一份协议类型。
- 只实现 `init`、`sync`、`version`。不得迁移 `add`、`update`、`tool adopt/upgrade/rollback/status`、Git 发布、旧 lock 文件或 `--root/--repository/--ref` 双路径。
- 不在日志、错误、JSON 或测试失败信息中打印完整 token。错误只显示脱敏 token 或服务端错误摘要。
- 只有 `POST /api/v1/sync` 成功且契约合法后，才可读取任何“上次期望状态”。缓存只能保存按 sha256 命名的已校验 blob，不能保存可替代服务端响应的期望状态。
- `--dry-run` 不下载安装资产、不创建安装目录、不写 install ID/摘要/恢复记录、不调用安装 driver、不回报；不得通过创建持久化 lock 文件来绕过此限制。
- 安装资产必须带 64 位小写十六进制 sha256。服务端提供的命令只能是结构化 argv；禁止拼接 shell 命令、调用 `sh -c`/`cmd /c` 或自动 `sudo`。
- 单项 blocked 或失败只记录该项；其他项继续。只有参数/配置错误退出 2，只有全部一致或成功才退出 0。
- 工作区可能含既有改动。执行者先运行 `git status --short`；不得 reset、checkout 或覆盖不属于本任务的修改。
- 每个任务完成后只提交该任务涉及的文件；本地 commit 不要求运行全仓门禁，但本任务测试必须已由红转绿。

**Review Focus:**

- 检查每个成功 `sync` 都先联系服务端；断网、5xx、坏 JSON、缺 `state_id`、协议版本不符时没有读取旧目标并继续安装的路径。
- 检查 `--dry-run` 前后配置目录、状态目录、缓存目录和安装目录均无持久变化，且没有 report 请求。
- 检查缺 sha256、摘要不符、归档穿越/软链、验证失败、rename 失败都不会留下被替换的目标，恢复副本有确定路径和清理规则。
- 检查 release/npm/brew/self 的“检测到的归属”和“期望 driver”不一致时 blocked，且任何分支都不会执行 sudo 或 shell。
- 检查并发锁覆盖同步全流程，包括自更新后的 `exec` 链；conflict 时不触碰 install ID 和安装文件。
- 检查逐项执行有明确 `defer/recover` 式边界：panic 或 driver 错误转成该项失败，不跳到下一项却不回报，也不终止后续项。
- 检查自更新原子替换、失败恢复和防无限重入；无独立自更新命令。
- 检查最终删除的是旧根目录 main package，而不是把旧控制面文件复制到新目录后改名。

---

## 任务 1：冻结共享同步契约

**Files:**
- Create: `internal/protocol/types.go`
- Create: `internal/protocol/validate.go`
- Test: `internal/protocol/validate_test.go`

**Interfaces:**

```go
const APIVersion = 1

func (r SyncRequest) Validate() error
func (r SyncResponse) Validate(dryRun bool) error

type SyncRequest struct {
    APIVersion int             `json:"api_version"`
    DryRun     bool            `json:"dry_run,omitempty"`
    Machine    MachineInfo     `json:"machine"`
    Inventory  []InventoryItem `json:"inventory"`
}

type SyncResponse struct {
    APIVersion   int          `json:"api_version"`
    StateID      string       `json:"state_id"`
    Tools        []ToolTarget `json:"tools"`
    ClientUpdate *ClientUpdate `json:"client_update,omitempty"`
}

type SyncReportRequest struct {
    APIVersion int          `json:"api_version"`
    StateID    string       `json:"state_id"`
    Results    []SyncResult `json:"results"`
}

type SyncResult struct {
    Surface string `json:"surface"`
    Kind    string `json:"kind"`
    ID      string `json:"id"`
    Action  string `json:"action"`
    Status  string `json:"status"`
    From    string `json:"from,omitempty"`
    To      string `json:"to,omitempty"`
    Reason  string `json:"reason,omitempty"`
}

type ToolTarget struct {
    Kind        string        `json:"kind"`
    ID          string        `json:"id"`
    Version     string        `json:"version"`
    Install     InstallSpec   `json:"install"`
    Verify      []string      `json:"verify,omitempty"`
    Blocked     string        `json:"blocked,omitempty"`
}

type InstallSpec struct {
    Driver  string         `json:"driver"`
    Release *ReleaseSpec   `json:"release,omitempty"`
    NPM     *NPMSpec       `json:"npm,omitempty"`
    Brew    *BrewSpec      `json:"brew,omitempty"`
    Self    *SelfSpec      `json:"self,omitempty"`
}
```

`Artifact` 的字段固定为 `url`、`sha256`、`size`、`format`、`entry`；`ReleaseSpec` 另含 `command`、`dir`；`NPMSpec` 含 `package`（精确 `name@version`）；`BrewSpec` 含 `formula` 和 `version`；`SelfSpec` 含 token 数组形式的 `update`。`Verify` 为空表示执行 `[install.command, "--version"]`，非空则原样作为 argv。各 driver 只允许自己的字段非空。服务端将 `DryRun=true` 视为只计算计划、不注册或改名机器、不产生 `state_id` 的请求；CLI 对 dry-run 不要求 `state_id`。

- [ ] 在 `validate_test.go` 写表驱动测试，先覆盖合法 release、缺 sha256、摘要非小写十六进制、两个 driver 同时出现、未知 driver、npm 版本范围 `^1.2.3`、空 argv、argv 含 NUL、dry-run 无 `state_id`、正常响应缺 `state_id`。核心断言写成：

```go
got := response.Validate(false)
if !errors.Is(got, ErrMissingChecksum) {
    t.Fatalf("Validate() = %v, want ErrMissingChecksum", got)
}
```

- [ ] 运行 `go test ./internal/protocol`，确认因类型和校验函数尚不存在而失败。
- [ ] 写 DTO 和纯函数校验。错误用可 `errors.Is` 的哨兵值；不要在这里发网络请求或读文件。`SyncResponse.Validate(false)` 要求非空 `StateID`，`Validate(true)` 不要求；客户端检查 `APIVersion == 1`，不能忽略更高版本。`SyncReportRequest.Validate()` 要求非空 `state_id`、合法 surface/status，并拒绝重复的 `(surface,kind,id)`。
- [ ] 再写 JSON round-trip 测试，确认未知可选字段不会改变已知字段，且没有 `interface{}` 参数或脚本字符串字段。
- [ ] 运行 `go test ./internal/protocol`；预期 PASS。
- [ ] Commit：`git add internal/protocol && git commit -m "feat(cli): define versioned sync protocol"`。

## 任务 2：建立新入口、最小配置与 init/version

**Files:**
- Create: `ces-cli/main.go`
- Create: `ces-cli/internal/app/app.go`
- Create: `ces-cli/internal/app/app_test.go`
- Create: `ces-cli/internal/config/config.go`
- Create: `ces-cli/internal/config/config_test.go`

**Interfaces:**

```go
type Config struct {
    Server  ServerConfig  `toml:"server"`
    Machine MachineConfig `toml:"machine"`
    Tools   DirOverride   `toml:"tools"`
    Install DirOverride   `toml:"install"`
}

func DefaultPath(lookup func(string) (string, bool), home string) (string, error)
func Load(path string) (Config, error)
func WriteNew(path string, cfg Config, force bool) error

func Run(ctx context.Context, args []string, deps Dependencies) int
```

`ServerConfig` 只有 `url`、`token`；`MachineConfig` 只有可选 `name`；两个目录覆盖只接受非空绝对路径。已有配置且 `force=false` 返回 `ErrConfigExists`。`WriteNew` 使用同目录临时文件、`0600`、fsync 后 rename，不能先截断原文件。

- [ ] 在 `config_test.go` 写失败测试：最小 TOML 可加载；缺 URL/token、非 http(s) URL、相对目录、旧 `[repository]` 配置均失败；写出的文件权限为 `0600`；第二次 init 不覆盖；`force=true` 才替换。
- [ ] 在 `app_test.go` 用内存 stdout/stderr 和临时 HOME 写失败测试：`init --server http://x --token secret-value` 成功且输出不含 `secret-value`；重复 init 返回 2；未知命令、`sync --root`、`add` 均返回 2；`version` 输出注入的版本。把 `Run` 的返回码作为唯一退出判断，`main` 只调用 `os.Exit(Run(...))`。
- [ ] 运行 `go test ./ces-cli/...`，确认失败。
- [ ] 实现命令路由、配置加载/写入和 `init`、`version`。任务 9 接线前不注册假的 `sync` 命令；不要把返回“未实现”的分支作为产品入口。`init` 不访问网络，不读取环境里的 token。
- [ ] 运行 `go test ./ces-cli/...`；预期 PASS，并手工运行 `go run ./ces-cli version`。
- [ ] Commit：`git add ces-cli && git commit -m "feat(cli): add minimal config and init commands"`。

## 任务 3：install ID、摘要、原子状态与无写入并发锁

**Files:**
- Create: `ces-cli/internal/localstate/store.go`
- Create: `ces-cli/internal/localstate/store_test.go`
- Create: `ces-cli/internal/localstate/lock_unix.go`
- Create: `ces-cli/internal/localstate/lock_windows.go`
- Create: `ces-cli/internal/localstate/lock_unix_test.go`

**Interfaces:**

```go
func StateDir(lookup func(string) (string, bool), home string) (string, error)
func CacheDir(lookup func(string) (string, bool), home string) (string, error)

type Store struct { Dir string }
func (s Store) ReadInstallID() (string, bool, error)
func (s Store) EnsureInstallID(random io.Reader) (string, error)
func (s Store) WriteSummary(Summary) error

type Summary struct {
    StateID   string                    `json:"state_id"`
    Results   []ItemSummary             `json:"results"`
    Inventory []protocol.InventoryItem  `json:"inventory"`
    UpdatedAt time.Time                 `json:"updated_at"`
}

type Guard interface {
    Close() error
    KeepAcrossExec() error
}
func Acquire(configDir string) (Guard, error)
```

状态目录优先 `CES_STATE`，否则 `$XDG_STATE_HOME/ces`，否则 `~/.local/state/ces`；缓存同理使用 `CES_CACHE`。ID 用 128 bit 随机数的 RFC 4122 UUID 文本。状态写入必须是同目录临时文件 + rename；`EnsureInstallID` 用独占创建，竞争失败时重新读取已有 ID。

锁不创建任何文件：在 macOS/Linux 对**已有配置目录的文件描述符**做非阻塞 `flock(LOCK_EX|LOCK_NB)`。`init --force` 也先取得同一目录锁再替换配置，因此 rename 不会换掉被锁的 inode。锁文件描述符在自更新 `exec` 时保留；成功继续同步前不得释放。Windows 构建实现同一接口但返回 `ErrUnsupportedLock`，调用方在锁失败后不得继续。

- [ ] 写失败测试覆盖：`CES_STATE` 优先；两个 store 竞争只产生一个 install ID；坏摘要不会覆盖上一份有效摘要；非法已有 ID 返回错误而非悄悄重置；两个独立进程/文件描述符竞争目录锁时第二个立即得到 `ErrSyncBusy`；释放后可再取得；取得并释放锁前后目录内容完全相同。
- [ ] 增加锁继承测试：默认描述符带 close-on-exec；仅在即将成功调用自更新 `Exec` 前调用 `KeepAcrossExec`。若 `Exec` 返回失败，调用方必须恢复 close-on-exec，避免后续 npm/brew 子进程无意继承锁。
- [ ] 写 dry-run 状态测试：模拟一次仅使用 `ReadInstallID` 的流程，断言不存在的 `$CES_STATE`、`$CES_CACHE` 仍未创建。不要把“创建后删除空 lock 文件”当作通过。
- [ ] 运行 `go test ./ces-cli/internal/localstate`；确认失败。
- [ ] 实现目录解析、原子写、install ID 和锁。锁只协调 ces 进程，不能依赖 PID 文件；进程崩溃由内核释放。给接口增加编译期 `var _ Guard = (*unixGuard)(nil)`，并运行 `GOOS=windows go test -run '^$' ./ces-cli/internal/localstate` 确认 Windows 文件可编译。
- [ ] 运行 `go test ./ces-cli/internal/localstate`；预期 PASS。
- [ ] Commit：`git add ces-cli/internal/localstate && git commit -m "feat(cli): add local state and sync lock"`。

## 任务 4：探测本机工具，不猜测服务端目标

**Files:**
- Create: `ces-cli/internal/inventory/inventory.go`
- Create: `ces-cli/internal/inventory/probe_unix.go`
- Create: `ces-cli/internal/inventory/probe_windows.go`
- Test: `ces-cli/internal/inventory/inventory_test.go`

**Interfaces:**

```go
type Observation struct {
    Found     bool
    Version   string
    Path      string
    RealPath  string
    Owner     string
    Managed   bool
}

func (p Prober) Inventory(ctx context.Context) ([]protocol.InventoryItem, error)
func (p Prober) Probe(ctx context.Context, target protocol.ToolTarget) (Observation, error)
```

请求里的 inventory 来自上次成功摘要和自己 manifest 中曾出现过的命令，不扫描并执行 PATH 中未知文件。收到成功响应后，`Probe` 才用 `LookPath` 定位 `target` 的命令，并用期望的 verify argv 取版本。`Observation.Owner` 至少区分 `ces`、`release`、`npm`、`brew`、`other`。探测不修改文件，单条验证命令有超时，stdout/stderr 有上限，失败不返回半份拼接版本。

- [ ] 写失败测试：临时 PATH 中的可执行脚本用 `--version` 输出 `1.2.3` 时得到 `Found=true`、该版本和真实路径；显式 verify argv `["tool", "version"]` 不被改写；找不到命令得到 `Found=false` 且没有其他观测值，而不是让整次 inventory 失败；命令超时/输出过大是该项探测错误；Cellar 或 `node_modules` 路径被归类为非 ces 管理；上次没有 inventory 时请求列表为空且没有执行临时 PATH 中任何脚本。
- [ ] 用 fake command runner 断言执行参数是切片、没有单独的 shell 参数，也不调用 `bash -c`。运行 `go test ./ces-cli/internal/inventory`，确认失败。
- [ ] 实现 manifest 读取、路径解析和受限版本探测。`filepath.EvalSymlinks` 失败则保留原路径并标为不能覆盖，不能猜目标。managed 仅在 manifest 同时记录相同 id、命令路径和本实现安装的路径时为 true。
- [ ] 运行 `go test ./ces-cli/internal/inventory`；预期 PASS。
- [ ] Commit：`git add ces-cli/internal/inventory && git commit -m "feat(cli): probe local tool inventory"`。

## 任务 5：实现严格的服务端 API 客户端

**Files:**
- Create: `ces-cli/internal/api/client.go`
- Test: `ces-cli/internal/api/client_test.go`

**Interfaces:**

```go
type Client struct { BaseURL *url.URL; Token string; HTTP *http.Client; MaxBody int64 }
func (c *Client) Sync(ctx context.Context, req protocol.SyncRequest) (protocol.SyncResponse, error)
func (c *Client) Report(ctx context.Context, req protocol.SyncReportRequest) error
```

只访问配置给出的 origin，不接受响应重定向到其他主机。请求带 Bearer token，响应 body 上限默认 8 MiB。v1 不对 `POST /sync` 做自动重试；超时或连接中断必须视为结果未知并停止安装，不能据此认定拿到了有效状态。非 2xx、Content-Type 不是 JSON、JSON 尾随垃圾、缺/多重 `state_id`、版本不匹配都返回可分类错误。

- [ ] 写失败 `httptest` 测试：正确设置方法、路径、Authorization 和 JSON；读取 dry-run 无 state ID 的响应；401/403/409 返回拒绝类错误；500、超时、错误 JSON、超大响应、跨主机 redirect 都失败；响应缺 `state_id` 时返回 `ErrInvalidResponse`。捕获错误字符串，断言不包含完整 token。
- [ ] 写 report 测试：原样携带 `state_id`，不无限重试；校验报告含每个已执行项目及 `surface`（`tool`/`client`），服务端 4xx 是报告失败而不是安装回滚理由。
- [ ] 运行 `go test ./ces-cli/internal/api`；确认失败。
- [ ] 实现 client。用 `http.NewRequestWithContext`、`io.LimitReader` 和 `DisallowUnknownFields` 的响应解码；服务端未知字段升级为不安全时，应由 api_version 向前升级而不是客户端盲目解码。合成错误时只给 URL 的 host/path，不给 userinfo 或 query。
- [ ] 运行 `go test ./ces-cli/internal/api`；预期 PASS。
- [ ] Commit：`git add ces-cli/internal/api && git commit -m "feat(cli): add strict sync API client"`。

## 任务 6：实现安全下载、release 安装、备份和恢复

**Files:**
- Create: `ces-cli/internal/install/blob.go`
- Create: `ces-cli/internal/install/files.go`
- Create: `ces-cli/internal/install/release.go`
- Test: `ces-cli/internal/install/release_test.go`

**Interfaces:**

```go
func (s BlobStore) Fetch(ctx context.Context, a protocol.Artifact) (string, error)

type Transaction interface {
    Replace(tempPath, target string) (Recovery, error)
    Rollback(Recovery) error
    Commit(Recovery) error
}
```

缓存文件路径只由校验过的 sha256 决定，下载先写同目录临时文件，核对长度和摘要后才 rename 到 `blobs/<sha256>`。目标替换必须使用目标目录内的临时文件与备份：先把旧目标原子移到固定恢复位置，再把已验证临时文件 rename 到目标；第二步失败立即恢复。验证成功才删除恢复副本。恢复元数据写本次失败恢复记录，下次同步先清理已经成功提交的临时项和可恢复的项；不能把“上次恢复文件”当成功备份无限保留。

release 只支持单二进制和以下格式的归档：`.tar.gz`、`.zip`；归档内必须恰有 `entry` 指定的一个普通文件。拒绝绝对路径、`..`、硬链、软链、设备文件、超出 `Artifact.Size` 或声明上限的条目，不调用外部解包命令。

- [ ] 写失败测试：sha 正确时只生成一个按 sha 命名的 blobs 文件；缺 sha、下载失败、摘要不符、超长度均不产生最终 blob；并发下载同一 blob 不会破坏成品。用旧文件内容 `"old"` 和不可验证新文件测试验证失败后内容仍为 `"old"`，且恢复临时文件被删除。
- [ ] 写归档测试：单普通文件成功；多余文件、路径穿越、软链、超大条目、空 entry 全部拒绝，旧目标不变。写权限测试：目标目录不可写、当前用户不拥有目标时得到 blocked，fake runner 没有任何调用。
- [ ] 运行 `go test ./ces-cli/internal/install -run 'Test(Blob|Release)'`；确认失败。
- [ ] 实现下载器、受限解包、临时安装文件和 release driver。执行验证 argv 前先完成替换；验证失败调用 `Rollback`；任一失败都把恢复信息留在本任务已确定的路径，供下一次同步恢复/清理。禁止用 `os.Rename` 跨文件系统搬 blob，目标临时文件必须由目标目录创建。
- [ ] 运行 `go test ./ces-cli/internal/install -run 'Test(Blob|Release)'`；预期 PASS。
- [ ] Commit：`git add ces-cli/internal/install && git commit -m "feat(cli): add safe release installation"`。

## 任务 7：增加 npm、brew、self driver 与归属保护

**Files:**
- Create: `ces-cli/internal/install/driver.go`
- Create: `ces-cli/internal/install/manager.go`
- Create: `ces-cli/internal/install/policy.go`
- Test: `ces-cli/internal/install/manager_test.go`
- Test: `ces-cli/internal/install/policy_test.go`

**Interfaces:**

```go
type Runner interface { Run(context.Context, []string, RunOptions) (Output, error) }
type Driver interface {
    Name() string
    Probe(context.Context, protocol.ToolTarget, Runner) (Observation, error)
    Apply(context.Context, ApplyRequest, Runner) (ApplyResult, error)
}
```

driver 只从结构化 spec 生成固定 argv。npm 只接受精确 `name@version`，安装前记录当前精确版本，验证失败时用旧精确版本恢复或按固定序列卸载本次新增包。brew 只用服务端明确给出的 formula/version 查当前状态；不搜索、不猜 formula、不运行 `brew upgrade` 猜目标，验证失败只在能按记录复用旧精确安装描述时恢复，否则该项失败并说明不能恢复，不能伪造成功。self 只替换 argv 中的白名单占位符，最终仍按切片 exec。

执行前统一检查：命令真实路径与 catalog 检测到的归属必须兼容；`release` 不得覆盖 npm/brew 管理路径；`npm` 只接管 npm 路径或明确空路径；`brew` 只接管 Cellar 对应 formula；`self` 只接管同一工具。目标或其父目录不可写、属主不是当前用户、命令/参数含 sudo、期望需要提权时返回 blocked。不要为了“验证可写”在 dry-run 中创建文件。

- [ ] 写 fake Runner 失败测试，逐字断言 argv：npm 是精确包版本，brew 不出现 `search`/`upgrade`，self 不含 `/bin/sh`、`-c`、`sudo`。测试安装后验证 argv 使用期望值，验证失败触发明确恢复序列；无旧精确描述时返回恢复失败，不声称已回滚。
- [ ] 写 policy 表驱动测试：release 目标在 Cellar/node_modules 被 blocked；npm 覆盖 release 文件被 blocked；brew 覆盖非对应 formula 被 blocked；只读目录、他属主、sudo 前缀均 blocked；blocked 时 Runner 调用次数为 0。匹配归属且权限满足时允许执行。
- [ ] 运行 `go test ./ces-cli/internal/install`；确认新增测试失败。
- [ ] 实现固定 driver 生成、Runner 的 `exec.CommandContext` 执行、路径/权限/归属策略及 manifest 写入。Runner 不接受字符串命令；日志只记录 argv 的命令名和参数个数，参数中可能含 token 时也需脱敏。manifest 仅在验证成功后原子写入，内容至少含工具 ID、版本、driver、命令真实路径和安装文件列表。
- [ ] 运行 `go test ./ces-cli/internal/install`；预期 PASS。
- [ ] Commit：`git add ces-cli/internal/install && git commit -m "feat(cli): add guarded package-manager drivers"`。

## 任务 8：实现 sync 内自更新与防重入

**Files:**
- Create: `ces-cli/internal/selfupdate/update.go`
- Test: `ces-cli/internal/selfupdate/update_test.go`

**Interfaces:**

```go
type Updater interface {
    Update(context.Context, protocol.ClientUpdate) (Restart, error)
}
type Restart interface { Exec(context.Context, []string, []string) error }
```

生产实现从 `os.Executable` 取得规范路径，使用任务 6 的校验下载和同文件系统原子替换能力，保留旧 executable 的恢复副本；更新后不关闭并发锁 fd，带内部环境标记和当前 `state_id` + 目标版本 `exec` 新二进制。环境标记只能由 updater 写入并被 app 读取，不作为服务端授权。若新进程再次拿到同一轮更新请求，返回失败而不是循环 exec。失败时恢复旧 executable 并返回可回报的 client 失败结果。

- [ ] 写失败测试：下载校验失败时原 executable 字节不变；验证通过时新文件替换且旧副本可用于失败恢复；替换后的 mode 与旧文件可执行位一致；成功路径只请求一次 `Exec` 并调用 `KeepAcrossExec` 保持同步锁；`Exec` 返错时恢复 close-on-exec 并继续走可汇报失败；同一 state ID + version 第二次出现返回 `ErrUpdateLoop`，不再次 exec；标记缺失时即使响应含更新也已按普通路径处理。
- [ ] 运行 `go test ./ces-cli/internal/selfupdate`；确认失败。
- [ ] 实现 updater，所有可替换路径通过注入的 `Executable`/`Restart` 测试，不在测试里真正覆盖测试二进制。不要增加 `self update` 命令。
- [ ] 运行 `go test ./ces-cli/internal/selfupdate`；预期 PASS。
- [ ] Commit：`git add ces-cli/internal/selfupdate && git commit -m "feat(cli): update the sync agent in place"`。

## 任务 9：编排 sync、逐项隔离、JSON 与退出码

**Files:**
- Create: `ces-cli/internal/syncagent/agent.go`
- Create: `ces-cli/internal/syncagent/result.go`
- Test: `ces-cli/internal/syncagent/agent_test.go`
- Modify: `ces-cli/internal/app/app.go`
- Test: `ces-cli/internal/app/sync_cli_test.go`

**Interfaces:**

```go
func (a Agent) Run(ctx context.Context, opts Options) (Summary, error)

type Options struct { DryRun, JSON bool }
type Summary struct { StateID string; Results []Result }
```

固定顺序：取得锁 → 非 dry-run 确保 install ID → 只读探测请求 inventory → `POST /sync` → 验证响应 → 若有 `client_update`，dry-run 只展示，非 dry-run 先更新并 `exec`，成功 `exec` 后当前进程不再安装或回报 → 对每个工具重新 probe、判断 skip、调用 driver；每项独立记录 `ok/failed/blocked` → 非 dry-run 即使有失败也回报全部结果 → 汇总退出码。driver 失败不能跳过后续项；报告调用失败使整体非零。绝不在 `/sync` 失败时进入工具循环。

`--json` 只输出一个稳定对象，包含 state ID、每项 action/status/from/to/reason 和 client update；日志写 stderr。`--dry-run --json` 也输出相同 shape，但 action 为“将执行”且没有实际报告结果。默认文本输出逐项一行，不输出完整 token 或完整 verify 参数中的未知秘密。

- [ ] 用 fake API、driver、inventory、updater、锁写失败集成测试：最小配置且 inventory 为空仍能安装；一致项 skip；升级/降级使用同一路径；第 1 项 blocked、第 2 项成功时两项都回报且退出 1；driver error 后第 2 项仍执行且最终退出 1；report 失败退出 1；API 超时/缺 state ID 时 driver 调用为 0 且不读旧 summary。
- [ ] 增加 dry-run 测试：服务器返回更新、安装、blocked 三类项时输出可解析 JSON，driver/updater/report 调用数全为 0，状态/缓存/安装目录快照不变。没有 install ID 也不创建。并发锁 busy 在 API 调用前退出 1，且不改 install ID。
- [ ] 增加自更新顺序测试：fake updater 成功 `Exec` 后工具 driver 和 report 在旧进程中的调用数均为 0；fake 新进程带标记进入时只执行一次工具流程；更新失败时调用 report 记录 client 失败并停止工具安装。
- [ ] 在 `app_test.go`/`sync_cli_test.go` 断言仅 `sync` 接受 `--dry-run`、`--json`，重复/未知参数和配置错误退出 2；服务端拒绝和业务失败退出 1；全成功退出 0。
- [ ] 运行 `go test ./ces-cli/internal/syncagent ./ces-cli/internal/app`；确认失败。
- [ ] 实现结果模型、逐项隔离（普通错误转结果，panic 在单工具边界恢复为 failed）、报告汇总和 app 接线。业务错误不得靠字符串匹配决定退出码；使用类型化结果。
- [ ] 运行 `go test ./ces-cli/internal/syncagent ./ces-cli/internal/app`；预期 PASS。
- [ ] Commit：`git add ces-cli/internal/syncagent ces-cli/internal/app && git commit -m "feat(cli): orchestrate idempotent sync runs"`。

## 任务 10：删除旧控制面，收敛构建与用户文档

**Files:**
- Modify: `go.mod`、`go.sum`（仅在删除后 `go mod tidy` 需要时）
- Modify: `Makefile`
- Modify: `README.md`、`docs/usage.md`、`examples/config.toml`
- Delete: 根目录旧客户端 `*.go`、对应根目录测试和 `testdata/sync-dryrun.out`、`e2e.sh`

**Interfaces:** 无新增运行时接口。最终入口命令固定为：

```make
build:
	go build -o bin/ces ./ces-cli

test:
	go test ./...
```

安装目标保留到 `/usr/local/bin/ces`，但由用户显式执行 `make install`，不要在测试或提交中执行系统安装。

- [ ] 先增加一个仓库结构测试或检查脚本断言 `ces-cli/` 下没有旧管理命令/锁文件标识；测试失败或用 `rg` 展示现存旧文件。检查表达式至少包括 `tool adopt`、`tool upgrade`、`tool rollback`、`tools.lock.d`、`skills.lock.d`、`git push`。
- [ ] 删除旧根目录 main package 及其测试，只保留共享 `internal/protocol` 和新 `ces-cli/`。不要删除 `ces-server/`、`docs/superpowers/` 或用户未提交的说明文件；删除前用 `git status` 确认目标。并非从旧文件“搬过去再保留一份”，避免出现两个 CLI。
- [ ] 把示例和文档改成最小配置与 `init/sync/version` 三种命令，明确服务端地址/token 来源、设备 token 首次绑定机器、dry-run 语义和 blocked 不自动提权。删除 Git、仓库、`--root`、GitHub token、旧同步模式的操作说明，不保留兼容段落。
- [ ] 更新 Makefile 和任何 install 脚本的包路径；运行 `rg` 检查根目录构建仍引用旧 `github.com/yujinping/ces` 作为 main 或旧主文件名。旧模块内 import 应只剩共享包的新路径。
- [ ] 运行 `gofmt -w ces-cli internal/protocol`、`go mod tidy`、`go test ./...`、`go build -o /tmp/ces ./ces-cli`。再做一次 CLI 冒烟：`/tmp/ces version`；在临时 HOME 用假的 `CES_STATE`/`CES_CACHE` 执行 `init` 和 `sync --dry-run --json`，确认仅零网络失败时也不留下状态或输出 token。
- [ ] 只暂存本任务的新目录、构建/文档文件和已确认的删除路径，提交 `git commit -m "refactor(cli): remove legacy control plane"`。若工作区包含先前未提交且不能纳入本任务的改动，停止并询问；不要用 `git add -A` 夹带它们。

---

## 完成判定

- [ ] 从干净检出运行 `go test ./...` 全部通过；macOS 至少实跑一次目录锁、原子替换和恢复测试。若在 Windows 构建，本机同步在拿锁阶段明确失败且没有安装副作用。
- [ ] `go list ./...` 中存在 `internal/protocol` 和 `ces-cli/...`，根目录不再是 main package；`rg` 在 `ces-cli/` 找不到旧管理命令、Git 发布、旧 lock 文件或 shell 执行入口。
- [ ] 用接口文档逐条走查 spec 的 9 条验收，能在上述测试名中指出对应断言。不得用“靠人工确保”替代其中任一自动测试。
- [ ] 检查 `git diff --stat` 与逐任务 commit 映射；确认没有把旧控制面代码复制到新路径，也没有遗留无调用的兼容命令。
