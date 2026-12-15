package main

import (
	"fmt"
	"os"
)

// cmdSelf 是 self 子命令入口。阶段 0 只提供空壳，自更新在阶段 4 实现
// （见 docs/plan-tools.md：self update / rollback / 文档与发布）。
func cmdSelf(args []string) int {
	fmt.Fprintln(os.Stderr, "错误: self 子命令尚未实现（docs/plan-tools.md 阶段 4 起提供）")
	return 2
}
