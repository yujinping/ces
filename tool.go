package main

import (
	"fmt"
	"os"
)

// cmdTool 是 tool 子命令入口。阶段 0 只提供空壳，行为在阶段 1 起填充
// （见 docs/plan-tools.md：tools/ 锁、release driver、tool sync/status/upgrade）。
func cmdTool(args []string) int {
	fmt.Fprintln(os.Stderr, "错误: tool 子命令尚未实现（docs/plan-tools.md 阶段 1 起提供）")
	return 2
}
