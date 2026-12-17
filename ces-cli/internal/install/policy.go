package install

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yujinping/ces/ces-cli/internal/inventory"
	"github.com/yujinping/ces/internal/protocol"
)

type BlockedError struct {
	Reason string
}

func (e *BlockedError) Error() string { return e.Reason }

func IsBlocked(err error) bool {
	var blockedErr *BlockedError
	return errors.As(err, &blockedErr)
}

func blocked(format string, args ...any) error {
	return &BlockedError{Reason: fmt.Sprintf(format, args...)}
}

// Policy decides whether an install may proceed without escalating privileges.
type Policy struct {
	UID     func() uint32
	OwnerOf func(path string) (uint32, error)
}

func (p Policy) uid() uint32 {
	if p.UID != nil {
		return p.UID()
	}
	return currentUID()
}

func (p Policy) ownerOf(path string) (uint32, error) {
	if p.OwnerOf != nil {
		return p.OwnerOf(path)
	}
	return fileOwnerUID(path)
}

// Check returns a *BlockedError when the target requires privileges, belongs to
// another package manager, or would overwrite a path ces does not own.
func (p Policy) Check(target protocol.ToolTarget, obs inventory.Observation) error {
	if err := checkArgvSafety(target); err != nil {
		return err
	}
	if obs.Found && obs.Unresolved {
		return blocked("cannot resolve command path %s", obs.Path)
	}
	uid := p.uid()
	switch target.Install.Driver {
	case protocol.DriverRelease:
		return p.checkRelease(target, obs, uid)
	case protocol.DriverNPM:
		return p.checkNPM(target, obs, uid)
	case protocol.DriverBrew:
		return p.checkBrew(target, obs, uid)
	case protocol.DriverSelf:
		return p.checkSelf(target, obs, uid)
	default:
		return blocked("unsupported driver %q", target.Install.Driver)
	}
}

func checkArgvSafety(target protocol.ToolTarget) error {
	var argv []string
	argv = append(argv, target.Verify...)
	switch target.Install.Driver {
	case protocol.DriverRelease:
		if target.Install.Release != nil {
			argv = append(argv, target.Install.Release.Command)
		}
	case protocol.DriverNPM:
		if target.Install.NPM != nil {
			argv = append(argv, target.Install.NPM.Command, target.Install.NPM.Package)
		}
	case protocol.DriverBrew:
		if target.Install.Brew != nil {
			argv = append(argv, target.Install.Brew.Command, target.Install.Brew.Formula)
		}
	case protocol.DriverSelf:
		if target.Install.Self != nil {
			argv = append(argv, target.Install.Self.Command)
			argv = append(argv, target.Install.Self.Update...)
		}
	}
	for _, arg := range argv {
		base := strings.ToLower(filepath.Base(strings.TrimSpace(arg)))
		if base == "sudo" {
			return blocked("sudo is not allowed")
		}
		switch base {
		case "sh", "bash", "zsh", "dash", "cmd", "cmd.exe", "powershell", "powershell.exe":
			return blocked("shell execution is not allowed")
		}
	}
	return nil
}

func (p Policy) checkRelease(target protocol.ToolTarget, obs inventory.Observation, uid uint32) error {
	spec := target.Install.Release
	if spec == nil {
		return blocked("missing release spec")
	}
	if obs.Found && (obs.Owner == inventory.OwnerBrew || obs.Owner == inventory.OwnerNPM) {
		return blocked("command %s is managed by %s", obs.Path, obs.Owner)
	}
	if isBrewManagedPath(spec.Dir) || isNPMManagedPath(spec.Dir) {
		return blocked("release dir %s is managed by another package manager", spec.Dir)
	}
	targetPath := filepath.Join(spec.Dir, spec.Command)
	if isBrewManagedPath(targetPath) || isNPMManagedPath(targetPath) {
		return blocked("release target %s is managed by another package manager", targetPath)
	}
	if err := p.checkDirWritable(spec.Dir, uid); err != nil {
		return err
	}
	return p.checkFileReplaceable(targetPath, uid)
}

func (p Policy) checkNPM(target protocol.ToolTarget, obs inventory.Observation, uid uint32) error {
	if !obs.Found {
		return nil
	}
	switch obs.Owner {
	case inventory.OwnerNPM, inventory.OwnerCES:
	default:
		return blocked("npm driver cannot replace %s path %s", obs.Owner, obs.Path)
	}
	if err := p.checkDirWritable(filepath.Dir(obs.Path), uid); err != nil {
		return err
	}
	if obs.RealPath != "" && obs.RealPath != obs.Path {
		if err := p.checkDirWritable(filepath.Dir(obs.RealPath), uid); err != nil {
			return err
		}
	}
	return nil
}

func (p Policy) checkBrew(target protocol.ToolTarget, obs inventory.Observation, uid uint32) error {
	spec := target.Install.Brew
	if spec == nil {
		return blocked("missing brew spec")
	}
	if !obs.Found {
		return nil
	}
	switch obs.Owner {
	case inventory.OwnerBrew:
		needle := "/Cellar/" + spec.Formula + "/"
		if !strings.Contains(filepath.ToSlash(obs.RealPath), needle) {
			return blocked("brew path %s does not belong to formula %s", obs.RealPath, spec.Formula)
		}
	case inventory.OwnerCES:
	default:
		return blocked("brew driver cannot replace %s path %s", obs.Owner, obs.Path)
	}
	if err := p.checkDirWritable(filepath.Dir(obs.RealPath), uid); err != nil {
		return err
	}
	if obs.Path != "" && obs.Path != obs.RealPath {
		if err := p.checkDirWritable(filepath.Dir(obs.Path), uid); err != nil {
			return err
		}
	}
	return nil
}

func (p Policy) checkSelf(target protocol.ToolTarget, obs inventory.Observation, uid uint32) error {
	if !obs.Found {
		return nil
	}
	switch obs.Owner {
	case inventory.OwnerCES, inventory.OwnerRelease:
	default:
		return blocked("self update cannot replace %s path %s", obs.Owner, obs.Path)
	}
	if err := p.checkDirWritable(filepath.Dir(obs.Path), uid); err != nil {
		return err
	}
	return p.checkOwnedByUser(obs.Path, uid)
}

func (p Policy) checkDirWritable(dir string, uid uint32) error {
	cur := filepath.Clean(dir)
	for {
		info, err := os.Stat(cur)
		if err == nil {
			if !info.IsDir() {
				return blocked("not a directory: %s", cur)
			}
			owner, err := p.ownerOf(cur)
			if err != nil {
				return err
			}
			if owner != uid {
				return blocked("directory %s is not owned by the current user", cur)
			}
			if info.Mode().Perm()&0o200 == 0 {
				return blocked("directory %s is not writable", cur)
			}
			return nil
		}
		if !os.IsNotExist(err) {
			return err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return blocked("no existing parent directory for %s", dir)
		}
		cur = parent
	}
}

func (p Policy) checkFileReplaceable(path string, uid uint32) error {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return blocked("target %s is a symlink", path)
	}
	if !info.Mode().IsRegular() {
		return blocked("target %s is not a regular file", path)
	}
	owner, err := p.ownerOf(path)
	if err != nil {
		return err
	}
	if owner != uid {
		return blocked("target %s is not owned by the current user", path)
	}
	return nil
}

func (p Policy) checkOwnedByUser(path string, uid uint32) error {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	owner, err := p.ownerOf(path)
	if err != nil {
		return err
	}
	if owner != uid {
		return blocked("path %s is not owned by the current user", path)
	}
	return nil
}

func isBrewManagedPath(p string) bool {
	p = filepath.ToSlash(p)
	return strings.Contains(p, "/Cellar/") || strings.Contains(p, "/homebrew/") || strings.Contains(p, "/linuxbrew/")
}

func isNPMManagedPath(p string) bool {
	return strings.Contains(filepath.ToSlash(p), "/node_modules/")
}
