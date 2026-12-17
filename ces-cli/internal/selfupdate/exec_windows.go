//go:build windows

package selfupdate

import "errors"

func defaultExec(path string, argv []string, env []string) error {
	return errors.New("self update exec is not supported on Windows")
}
