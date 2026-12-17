//go:build unix

package selfupdate

import "syscall"

func defaultExec(path string, argv []string, env []string) error {
	return syscall.Exec(path, argv, env)
}
