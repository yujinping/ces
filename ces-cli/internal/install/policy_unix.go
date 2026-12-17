//go:build unix

package install

import (
	"fmt"
	"os"
	"syscall"
)

func currentUID() uint32 {
	return uint32(os.Geteuid())
}

func fileOwnerUID(path string) (uint32, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, fmt.Errorf("cannot read owner of %s", path)
	}
	return st.Uid, nil
}
