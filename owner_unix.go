//go:build !windows

package main

import (
	"fmt"
	"os"
	"syscall"
)

// ownerOf 返回文件属主 uid（用于防误伤判断）。
func ownerOf(path string) string {
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d", st.Uid)
}
