package install

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

type Recovery struct {
	Target string
	Backup string
	Temp   string
	HadOld bool
}

type Transaction interface {
	Replace(tempPath, target string) (Recovery, error)
	Rollback(Recovery) error
	Commit(Recovery) error
}

type recoveryRecord struct {
	Target string `json:"target"`
	Backup string `json:"backup"`
	Temp   string `json:"temp"`
	HadOld bool   `json:"had_old"`
}

// FileTransaction swaps verified temp files into place with a fixed backup
// path (<target>.ces-bak) and a recovery record under <state>/recovery.
type FileTransaction struct {
	RecoveryDir string
	renameFunc  func(string, string) error
	removeFunc  func(string) error
	statFunc    func(string) (os.FileInfo, error)
}

func NewFileTransaction(stateDir string) *FileTransaction {
	return &FileTransaction{
		RecoveryDir: stateDir,
		renameFunc:  os.Rename,
		removeFunc:  os.Remove,
		statFunc:    os.Lstat,
	}
}

func (t *FileTransaction) rename(from, to string) error {
	if t.renameFunc != nil {
		return t.renameFunc(from, to)
	}
	return os.Rename(from, to)
}

func (t *FileTransaction) remove(path string) error {
	if t.removeFunc != nil {
		return t.removeFunc(path)
	}
	return os.Remove(path)
}

func (t *FileTransaction) stat(path string) (os.FileInfo, error) {
	if t.statFunc != nil {
		return t.statFunc(path)
	}
	return os.Lstat(path)
}

func (t *FileTransaction) recordPath(target string) string {
	sum := sha256.Sum256([]byte(target))
	return filepath.Join(t.RecoveryDir, "recovery", hex.EncodeToString(sum[:16])+".json")
}

func (t *FileTransaction) writeRecord(rec recoveryRecord) error {
	path := t.recordPath(rec.Target)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".rec-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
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

func (t *FileTransaction) removeRecord(target string) error {
	err := os.Remove(t.recordPath(target))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Replace moves the existing target to a fixed backup path, then renames the
// verified temp file into place. A failure of the second rename restores the
// original target immediately.
func (t *FileTransaction) Replace(tempPath, target string) (Recovery, error) {
	if _, err := t.stat(tempPath); err != nil {
		return Recovery{}, fmt.Errorf("temp file missing: %w", err)
	}
	backup := target + ".ces-bak"
	if _, err := t.stat(backup); err == nil {
		return Recovery{}, fmt.Errorf("stale recovery backup exists: %s", backup)
	} else if !isMissing(err) {
		return Recovery{}, err
	}

	hadOld := false
	if _, err := t.stat(target); err == nil {
		hadOld = true
	} else if !isMissing(err) {
		return Recovery{}, err
	}

	rec := recoveryRecord{Target: target, Backup: backup, Temp: tempPath, HadOld: hadOld}
	if err := t.writeRecord(rec); err != nil {
		return Recovery{}, err
	}
	if hadOld {
		if err := t.rename(target, backup); err != nil {
			_ = t.removeRecord(target)
			return Recovery{}, err
		}
	}
	if err := t.rename(tempPath, target); err != nil {
		if hadOld {
			if rerr := t.rename(backup, target); rerr != nil {
				return Recovery{}, fmt.Errorf("replace failed: %v; restore failed: %v", err, rerr)
			}
		}
		_ = t.remove(tempPath)
		_ = t.removeRecord(target)
		return Recovery{}, err
	}
	return Recovery{Target: target, Backup: backup, Temp: tempPath, HadOld: hadOld}, nil
}

func (t *FileTransaction) Rollback(rec Recovery) error {
	if rec.HadOld {
		if _, err := t.stat(rec.Target); err == nil {
			if rerr := t.remove(rec.Target); rerr != nil && !isMissing(rerr) {
				return rerr
			}
		} else if !isMissing(err) {
			return err
		}
		if err := t.rename(rec.Backup, rec.Target); err != nil {
			return fmt.Errorf("restore backup: %w", err)
		}
	} else {
		if err := t.remove(rec.Target); err != nil && !isMissing(err) {
			return err
		}
	}
	if rec.Temp != "" {
		_ = t.remove(rec.Temp)
	}
	return t.removeRecord(rec.Target)
}

func (t *FileTransaction) Commit(rec Recovery) error {
	if rec.HadOld {
		if err := t.remove(rec.Backup); err != nil && !isMissing(err) {
			return err
		}
	}
	if rec.Temp != "" {
		_ = t.remove(rec.Temp)
	}
	return t.removeRecord(rec.Target)
}

// RecoverPending reconciles recovery records left by a previous crashed run:
// unfinished swaps are restored, completed swaps have their backups cleaned.
func (t *FileTransaction) RecoverPending() error {
	dir := filepath.Join(t.RecoveryDir, "recovery")
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, ent := range ents {
		if ent.IsDir() {
			continue
		}
		path := filepath.Join(dir, ent.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var rec recoveryRecord
		if err := json.Unmarshal(data, &rec); err != nil {
			return fmt.Errorf("corrupt recovery record %s: %w", path, err)
		}
		if err := t.recoverRecord(rec); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func (t *FileTransaction) recoverRecord(rec recoveryRecord) error {
	_, tempErr := t.stat(rec.Temp)
	tempExists := rec.Temp != "" && tempErr == nil
	_, targetErr := t.stat(rec.Target)
	targetExists := targetErr == nil
	_, backupErr := t.stat(rec.Backup)
	backupExists := rec.Backup != "" && backupErr == nil

	switch {
	case tempExists:
		// Swap did not finish.
		if !targetExists && backupExists {
			if err := t.rename(rec.Backup, rec.Target); err != nil {
				return err
			}
		} else if backupExists {
			_ = t.remove(rec.Backup)
		}
		_ = t.remove(rec.Temp)
	case !targetExists && backupExists:
		if err := t.rename(rec.Backup, rec.Target); err != nil {
			return err
		}
	default:
		if backupExists {
			if err := t.remove(rec.Backup); err != nil && !isMissing(err) {
				return err
			}
		}
	}
	return nil
}
