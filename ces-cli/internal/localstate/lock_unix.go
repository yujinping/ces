//go:build unix

package localstate

import (
	"errors"
	"os"
	"syscall"
)

type Guard interface {
	Close() error
	KeepAcrossExec() error
	RestoreCloseOnExec() error
}

var _ Guard = (*unixGuard)(nil)

type unixGuard struct {
	f *os.File
}

// Acquire takes a non-blocking exclusive flock on the existing config
// directory. No files are created; the kernel releases the lock if the
// process exits or crashes.
func Acquire(configDir string) (Guard, error) {
	f, err := os.Open(configDir)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, ErrSyncBusy
		}
		return nil, err
	}
	return &unixGuard{f: f}, nil
}

func (g *unixGuard) Close() error {
	if g.f == nil {
		return nil
	}
	f := g.f
	g.f = nil
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return f.Close()
}

func (g *unixGuard) KeepAcrossExec() error {
	if g.f == nil {
		return errors.New("lock is closed")
	}
	return setFDCloseOnExec(int(g.f.Fd()), false)
}

func (g *unixGuard) RestoreCloseOnExec() error {
	if g.f == nil {
		return errors.New("lock is closed")
	}
	return setFDCloseOnExec(int(g.f.Fd()), true)
}

func fcntlGetFD(fd int) (int, error) {
	r, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0)
	if errno != 0 {
		return 0, errno
	}
	return int(r), nil
}

func setFDCloseOnExec(fd int, on bool) error {
	flags, err := fcntlGetFD(fd)
	if err != nil {
		return err
	}
	if on {
		flags |= syscall.FD_CLOEXEC
	} else {
		flags &^= syscall.FD_CLOEXEC
	}
	_, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_SETFD, uintptr(flags))
	if errno != 0 {
		return errno
	}
	return nil
}
