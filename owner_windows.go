//go:build windows

package main

// ownerOf 在 Windows 上暂不判断属主。
func ownerOf(path string) string { return "" }
