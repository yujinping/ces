// Package localstate owns the client's local state, cache directories,
// install identity, summaries and the process-level sync lock.
package localstate

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yujinping/ces/internal/protocol"
)

var (
	ErrInvalidInstallID = errors.New("invalid install id")
	ErrInvalidSummary   = errors.New("invalid sync summary")
	ErrInvalidManifest  = errors.New("invalid install manifest")
	ErrSyncBusy         = errors.New("another ces sync is running")
	ErrUnsupportedLock  = errors.New("local sync lock is not supported on this platform")
)

// StateDir returns CES_STATE, else $XDG_STATE_HOME/ces, else ~/.local/state/ces.
func StateDir(lookup func(string) (string, bool), home string) (string, error) {
	if lookup != nil {
		if dir, ok := lookup("CES_STATE"); ok && strings.TrimSpace(dir) != "" {
			return dir, nil
		}
		if dir, ok := lookup("XDG_STATE_HOME"); ok && strings.TrimSpace(dir) != "" {
			return filepath.Join(dir, "ces"), nil
		}
	}
	if strings.TrimSpace(home) == "" {
		return "", fmt.Errorf("cannot determine home directory")
	}
	return filepath.Join(home, ".local", "state", "ces"), nil
}

// CacheDir returns CES_CACHE, else $XDG_CACHE_HOME/ces, else ~/.cache/ces.
func CacheDir(lookup func(string) (string, bool), home string) (string, error) {
	if lookup != nil {
		if dir, ok := lookup("CES_CACHE"); ok && strings.TrimSpace(dir) != "" {
			return dir, nil
		}
		if dir, ok := lookup("XDG_CACHE_HOME"); ok && strings.TrimSpace(dir) != "" {
			return filepath.Join(dir, "ces"), nil
		}
	}
	if strings.TrimSpace(home) == "" {
		return "", fmt.Errorf("cannot determine home directory")
	}
	return filepath.Join(home, ".cache", "ces"), nil
}

type Store struct {
	Dir string
}

type Summary struct {
	StateID   string                   `json:"state_id"`
	Results   []protocol.SyncResult    `json:"results"`
	Inventory []protocol.InventoryItem `json:"inventory"`
	UpdatedAt time.Time                `json:"updated_at"`
}

type ManifestEntry struct {
	Kind        string    `json:"kind"`
	ID          string    `json:"id"`
	Version     string    `json:"version"`
	Driver      string    `json:"driver"`
	CommandPath string    `json:"command_path"`
	Files       []string  `json:"files"`
	InstalledAt time.Time `json:"installed_at"`
}

type Manifest struct {
	Entries []ManifestEntry `json:"entries"`
}

func (s Store) installIDPath() string { return filepath.Join(s.Dir, "install_id") }
func (s Store) summaryPath() string   { return filepath.Join(s.Dir, "summary.json") }
func (s Store) manifestPath() string  { return filepath.Join(s.Dir, "manifest.json") }

func (s Store) ReadInstallID() (string, bool, error) {
	data, err := os.ReadFile(s.installIDPath())
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}
	id := strings.TrimSpace(string(data))
	if id == "" {
		// An empty file can be observed while another process is writing it.
		return "", false, nil
	}
	if !validUUID(id) {
		return "", false, fmt.Errorf("%w: %q", ErrInvalidInstallID, id)
	}
	return id, true, nil
}

// EnsureInstallID returns the persisted install ID, creating one atomically if
// needed. Concurrent creators race on O_EXCL; losers re-read the winner's ID.
func (s Store) EnsureInstallID(random io.Reader) (string, error) {
	if id, ok, err := s.ReadInstallID(); err != nil {
		return "", err
	} else if ok {
		return id, nil
	}
	if random == nil {
		random = rand.Reader
	}
	id, err := newUUID(random)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return "", err
	}
	f, err := os.OpenFile(s.installIDPath(), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return s.waitForInstallID()
		}
		return "", err
	}
	if _, err := f.WriteString(id + "\n"); err != nil {
		_ = f.Close()
		_ = os.Remove(s.installIDPath())
		return "", err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(s.installIDPath())
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return id, nil
}

func (s Store) waitForInstallID() (string, error) {
	for i := 0; i < 100; i++ {
		id, ok, err := s.ReadInstallID()
		if err != nil {
			return "", err
		}
		if ok {
			return id, nil
		}
		time.Sleep(5 * time.Millisecond)
	}
	return "", fmt.Errorf("%w: install id not readable after concurrent create", ErrInvalidInstallID)
}

func (s Store) WriteSummary(summary Summary) error {
	if strings.TrimSpace(summary.StateID) == "" {
		return fmt.Errorf("%w: missing state_id", ErrInvalidSummary)
	}
	if summary.UpdatedAt.IsZero() {
		return fmt.Errorf("%w: missing updated_at", ErrInvalidSummary)
	}
	data, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.summaryPath(), append(data, '\n'), 0o600)
}

func (s Store) ReadSummary() (Summary, bool, error) {
	data, err := os.ReadFile(s.summaryPath())
	if err != nil {
		if os.IsNotExist(err) {
			return Summary{}, false, nil
		}
		return Summary{}, false, err
	}
	var summary Summary
	if err := json.Unmarshal(data, &summary); err != nil {
		return Summary{}, false, fmt.Errorf("%w: %v", ErrInvalidSummary, err)
	}
	if strings.TrimSpace(summary.StateID) == "" {
		return Summary{}, false, fmt.Errorf("%w: missing state_id", ErrInvalidSummary)
	}
	return summary, true, nil
}

func (s Store) ReadManifest() (Manifest, error) {
	data, err := os.ReadFile(s.manifestPath())
	if err != nil {
		if os.IsNotExist(err) {
			return Manifest{}, nil
		}
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("%w: %v", ErrInvalidManifest, err)
	}
	return m, nil
}

func (s Store) WriteManifest(m Manifest) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.manifestPath(), append(data, '\n'), 0o600)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".ces-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(perm); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func validUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
				return false
			}
		}
	}
	if s[14] != '4' {
		return false
	}
	if s[19] != '8' && s[19] != '9' && s[19] != 'a' && s[19] != 'b' {
		return false
	}
	return true
}

func newUUID(r io.Reader) (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	var out [36]byte
	hex.Encode(out[0:8], b[0:4])
	out[8] = '-'
	hex.Encode(out[9:13], b[4:6])
	out[13] = '-'
	hex.Encode(out[14:18], b[6:8])
	out[18] = '-'
	hex.Encode(out[19:23], b[8:10])
	out[23] = '-'
	hex.Encode(out[24:36], b[10:16])
	return string(out[:]), nil
}
