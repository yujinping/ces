//go:build windows

package main

import "fmt"

// reexecSelf：Windows 不支持替换正在运行的可执行文件。
func reexecSelf(exe string, args []string) error {
	return fmt.Errorf("Windows 不支持自替换，请手工下载新版本")
}
