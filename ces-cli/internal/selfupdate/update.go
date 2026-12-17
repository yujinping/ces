// Package selfupdate replaces the running ces binary during sync and re-execs
// it with the sync lock still held. There is no standalone self-update command.
package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/yujinping/ces/ces-cli/internal/install"
	"github.com/yujinping/ces/internal/protocol"
)

const MarkerEnvKey = "CES_CLIENT_UPDATE"

var ErrUpdateLoop = errors.New("client update was already applied for this state")

type Guard interface {
	KeepAcrossExec() error
	RestoreCloseOnExec() error
}

type Restart interface {
	Exec(ctx context.Context, argv []string, env []string) error
}

type Updater interface {
	Update(ctx context.Context, update protocol.ClientUpdate) (Restart, error)
}

// Marker encodes the state_id and target version used for loop protection.
func Marker(stateID, version string) string {
	return stateID + ":" + version
}

func ParseMarker(value string) (stateID, version string, ok bool) {
	parts := strings.SplitN(value, ":", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

type FileUpdater struct {
	Executable func() (string, error)
	Blobs      *install.BlobStore
	Tx         install.Transaction
	Guard      Guard
	LookupEnv  func(string) (string, bool)
	StateID    string
	ExecFunc   func(path string, argv []string, env []string) error
	Args       []string
	BaseEnv    []string
}

// UpdateForState sets the per-run state ID and held sync lock guard before
// replacing the executable. The marker stamped on re-exec includes stateID so
// the new process can recognise its own update and avoid looping.
func (u *FileUpdater) UpdateForState(ctx context.Context, update protocol.ClientUpdate, stateID string, guard Guard) (Restart, error) {
	u.StateID = stateID
	u.Guard = guard
	return u.Update(ctx, update)
}

func (u *FileUpdater) Update(ctx context.Context, update protocol.ClientUpdate) (Restart, error) {
	if strings.TrimSpace(update.Version) == "" {
		return nil, fmt.Errorf("client update: missing version")
	}
	lookupEnv := u.LookupEnv
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	if value, ok := lookupEnv(MarkerEnvKey); ok {
		stateID, version, valid := ParseMarker(value)
		if valid && stateID == u.StateID && version == update.Version {
			return nil, ErrUpdateLoop
		}
	}

	exe := u.Executable
	if exe == nil {
		exe = os.Executable
	}
	exePath, err := exe()
	if err != nil {
		return nil, fmt.Errorf("locate executable: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil {
		exePath = resolved
	}
	exePath, err = filepath.Abs(exePath)
	if err != nil {
		return nil, err
	}
	oldInfo, err := os.Stat(exePath)
	if err != nil {
		return nil, fmt.Errorf("stat executable: %w", err)
	}
	blobPath, err := u.Blobs.Fetch(ctx, update.Artifact)
	if err != nil {
		return nil, err
	}

	dir := filepath.Dir(exePath)
	tmp, err := os.CreateTemp(dir, ".ces-self-*")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	src, err := os.Open(blobPath)
	if err != nil {
		cleanup()
		return nil, err
	}
	_, copyErr := io.Copy(tmp, src)
	_ = src.Close()
	if copyErr != nil {
		cleanup()
		return nil, copyErr
	}
	if err := tmp.Chmod(oldInfo.Mode().Perm()); err != nil {
		cleanup()
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}
	rec, err := u.Tx.Replace(tmpPath, exePath)
	if err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("replace executable: %w", err)
	}
	return &fileRestart{
		exePath:  exePath,
		guard:    u.Guard,
		tx:       u.Tx,
		rec:      rec,
		execFunc: u.ExecFunc,
		args:     u.Args,
		baseEnv:  u.BaseEnv,
		stateID:  u.StateID,
		version:  update.Version,
	}, nil
}

type fileRestart struct {
	exePath  string
	guard    Guard
	tx       install.Transaction
	rec      install.Recovery
	execFunc func(string, []string, []string) error
	args     []string
	baseEnv  []string
	stateID  string
	version  string
}

func (r *fileRestart) Exec(ctx context.Context, argv []string, env []string) error {
	if len(argv) == 0 {
		if len(r.args) > 0 {
			argv = r.args
		} else {
			argv = os.Args
		}
	}
	if env == nil {
		if len(r.baseEnv) > 0 {
			env = r.baseEnv
		} else {
			env = os.Environ()
		}
	}
	env = withEnv(env, MarkerEnvKey, Marker(r.stateID, r.version))
	execFunc := r.execFunc
	if execFunc == nil {
		execFunc = defaultExec
	}
	if r.guard != nil {
		if err := r.guard.KeepAcrossExec(); err != nil {
			return err
		}
	}
	if err := execFunc(r.exePath, argv, env); err != nil {
		if r.guard != nil {
			_ = r.guard.RestoreCloseOnExec()
		}
		if r.tx != nil {
			_ = r.tx.Rollback(r.rec)
		}
		return fmt.Errorf("exec updated client: %w", err)
	}
	return nil
}

func withEnv(env []string, key, value string) []string {
	out := make([]string, 0, len(env)+1)
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, prefix+value)
}
