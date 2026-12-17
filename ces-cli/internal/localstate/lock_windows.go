//go:build windows

package localstate

type Guard interface {
	Close() error
	KeepAcrossExec() error
	RestoreCloseOnExec() error
}

// Acquire is not supported on Windows: callers must stop when the lock fails.
func Acquire(configDir string) (Guard, error) {
	return nil, ErrUnsupportedLock
}
