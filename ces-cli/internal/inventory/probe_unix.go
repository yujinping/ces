//go:build !windows

package inventory

import "os/exec"

func resolveExecutable(name string) (string, error) {
	return exec.LookPath(name)
}
