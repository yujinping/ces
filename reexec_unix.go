//go:build !windows

package main

import (
	"os"
	"syscall"
)

// reexecSelf 用新二进制替换当前进程映像并重跑同一条命令。
func reexecSelf(exe string, args []string) error {
	return syscall.Exec(exe, args, os.Environ())
}
