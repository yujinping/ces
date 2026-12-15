package main

import (
	"fmt"
	"os"
)

// cmdSelf 是 self 子命令入口：目前只有自更新。
func cmdSelf(args []string) int {
	if len(args) == 0 || args[0] != "update" {
		fmt.Fprintln(os.Stderr, "用法: skills self update [--check] [--version V] [--json]")
		return 2
	}
	return cmdSelfUpdate(args[1:])
}
