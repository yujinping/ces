//go:build windows

package inventory

import (
	"os/exec"
	"strings"
)

func resolveExecutable(name string) (string, error) {
	path, err := exec.LookPath(name)
	if err == nil {
		return path, nil
	}
	if !strings.HasSuffix(strings.ToLower(name), ".exe") {
		return exec.LookPath(name + ".exe")
	}
	return "", err
}
