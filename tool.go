package main

import (
	"fmt"
	"os"
)

// cmdTool 是 tool 子命令入口。阶段 0 只提供空壳，行为在阶段 1 起填充
// （见 docs/plan-tools.md：tools/ 锁、release driver、tool sync/status/upgrade）。
func cmdTool(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "用法: skills tool sync|status|upgrade|adopt|rollback [...]")
		return 2
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "sync":
		return cmdToolSync(rest)
	case "status":
		return cmdToolStatus(rest)
	case "upgrade":
		return cmdToolUpgrade(rest)
	case "adopt":
		return cmdToolAdopt(rest)
	case "rollback":
		fmt.Fprintf(os.Stderr, "错误: tool %s 尚未实现（docs/plan-tools.md 阶段 4 起提供）\n", sub)
		return 2
	default:
		fmt.Fprintf(os.Stderr, "未知子命令 tool %s\n", sub)
		return 2
	}
}
