// ces 管理技能与 CLI 工具的清单：lock 入库、update 刷新、sync 部署到安装目录。
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"
)

// version 是默认版本号，须与最新 git tag 一致：go install 不经 ldflags，用的就是它；
// make / CI 构建时再用 -ldflags -X main.version=... 覆盖。
var version = "0.7.1"

const usageText = `ces — 计算机环境同步（技能 + CLI 工具，lock 入库、update 刷新、sync 部署）

用法:
  ces init   [--repo URL] [--ref REF] [--root DIR] [--dir DIR] [--machine NAME] [--config FILE] [--force]
  ces add    <技能> [--source URL] [--registry URL] [--ref REF] [--path DIR] [--commit SHA] [--vendor] [--existing] [--force]
  ces update [--dry-run] [--merge] [--to REF] [--migrate] [--yes] [--check] [--jobs N] [技能...]
  ces sync   [--dry-run] [--repository URL] [--ref REF] [--root DIR] [--dir DIR] [--only all|skills|tools]
  ces tool   sync|status|upgrade|adopt|rollback [...]   （也接受 ces tools）
  ces self   update [--check] [--version V] [--json]
  ces version | help

仓库与工作副本:
  repository  用户配置 [repository].repo/ref 指向的权威 Git 仓库；sync、tool sync/status/upgrade/adopt/rollback 默认使用它。
  workspace   本地 checkout；add、update 使用 [workspace].root，sync 只在显式 --root 时使用。
  --root DIR  指定 workspace。配置 [workspace].root 不会改变默认 sync 和工具发布的目标仓库。

说明:
  skills.lock.d/ 是技能清单（一技能一文件）；tools.lock.d/ 是 CLI 工具清单（一工具一文件）。
  sync 用 .skills-manifest.json 记录本机安装过的技能，用于收敛和清理。
  add/update 只修改本地 workspace，不 commit、不 push；提交推送仍由人完成。
  tool upgrade/adopt/rollback 通过内部裸仓库更新单个工具锁并推送；push 失败或 --no-push 时保存可重试的本机记录。
  同一工具在远端已被其他机器修改时报告冲突，不自动语义合并、不 force push。
  add --repo 和 sync --from 仍兼容一个周期，并提示改用 --source / --repository。
  ces self update 从 GitHub release 校验并原子替换自身；[tools].self_update=daily|always 时 sync 前检查。
  每台机器先用 ces init 写用户配置，再运行 ces sync。
`

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		fmt.Print(usageText)
		return 2
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "init":
		return cmdInit(rest)
	case "add":
		return cmdAdd(rest)
	case "update":
		return cmdUpdate(rest)
	case "sync":
		return cmdSync(rest)
	case "tool", "tools":
		return cmdTool(rest)
	case "self":
		return cmdSelf(rest)
	case "version", "-v", "--version":
		fmt.Printf("ces %s\n", version)
		return 0
	case "help", "-h", "--help":
		fmt.Print(usageText)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "未知命令 %q\n\n", cmd)
		fmt.Print(usageText)
		return 2
	}
}

// 并发数：不指定时按 CPU 数自动取，上限 9；显式 --jobs 时夹在 1~9。
const maxJobs = 9

func resolveJobs(flagVal, tasks int) int {
	if tasks < 1 {
		return 1
	}
	jobs := flagVal
	if jobs <= 0 {
		jobs = runtime.NumCPU()
	}
	if jobs < 1 {
		jobs = 1
	}
	if jobs > maxJobs {
		jobs = maxJobs
	}
	if jobs > tasks {
		jobs = tasks
	}
	return jobs
}

// commonFlags 注册所有子命令共用的参数。
func commonFlags(fs *flag.FlagSet) (root *string, jsonOut *bool) {
	root = fs.String("root", "", "本地工作副本目录（默认用配置 [workspace].root，或向上查找）")
	jsonOut = fs.Bool("json", false, "以 JSON 输出")
	return root, jsonOut
}
