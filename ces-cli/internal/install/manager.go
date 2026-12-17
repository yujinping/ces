package install

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/yujinping/ces/ces-cli/internal/inventory"
	"github.com/yujinping/ces/ces-cli/internal/localstate"
	"github.com/yujinping/ces/internal/protocol"
)

// Applier dispatches to the fixed driver named by the server, verifies the
// install, and records the managed files in the local manifest.
type Applier struct {
	Blobs        *BlobStore
	Tx           Transaction
	Store        localstate.Store
	Runner       Runner
	LookPath     func(string) (string, error)
	EvalSymlinks func(string) (string, error)
	Now          func() time.Time
}

func (a *Applier) Apply(ctx context.Context, target protocol.ToolTarget, obs inventory.Observation) (ApplyResult, error) {
	runner := a.Runner
	if runner == nil {
		runner = ExecRunner{}
	}
	var driver Driver
	switch target.Install.Driver {
	case protocol.DriverRelease:
		driver = &ReleaseDriver{Blobs: a.Blobs, Tx: a.Tx}
	case protocol.DriverNPM:
		driver = &NPMDriver{}
	case protocol.DriverBrew:
		driver = &BrewDriver{}
	case protocol.DriverSelf:
		driver = &SelfDriver{}
	default:
		return ApplyResult{}, fmt.Errorf("unsupported driver %q", target.Install.Driver)
	}
	result, err := driver.Apply(ctx, ApplyRequest{Target: target, Observation: obs}, runner)
	if err != nil {
		return result, err
	}
	cmdPath := result.CommandPath
	if cmdPath == "" {
		cmdPath = installCommandName(target)
	}
	if cmdPath != "" && !filepath.IsAbs(cmdPath) {
		lookPath := a.LookPath
		if lookPath == nil {
			lookPath = exec.LookPath
		}
		if resolved, err := lookPath(cmdPath); err == nil {
			cmdPath = resolved
		}
	}
	files := append([]string(nil), result.InstalledFiles...)
	if cmdPath != "" && filepath.IsAbs(cmdPath) {
		files = appendUnique(files, cmdPath)
		eval := a.EvalSymlinks
		if eval == nil {
			eval = filepath.EvalSymlinks
		}
		if realPath, err := eval(cmdPath); err == nil {
			files = appendUnique(files, realPath)
		}
	}
	result.CommandPath = cmdPath
	result.InstalledFiles = files
	if err := a.recordManifest(target, result); err != nil {
		return result, fmt.Errorf("record install manifest: %w", err)
	}
	return result, nil
}

func (a *Applier) recordManifest(target protocol.ToolTarget, result ApplyResult) error {
	manifest, err := a.Store.ReadManifest()
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if a.Now != nil {
		now = a.Now().UTC()
	}
	entry := localstate.ManifestEntry{
		Kind:        target.Kind,
		ID:          target.ID,
		Version:     target.Version,
		Driver:      target.Install.Driver,
		CommandPath: result.CommandPath,
		Files:       result.InstalledFiles,
		InstalledAt: now,
	}
	replaced := false
	for i := range manifest.Entries {
		if manifest.Entries[i].Kind == entry.Kind && manifest.Entries[i].ID == entry.ID {
			manifest.Entries[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		manifest.Entries = append(manifest.Entries, entry)
	}
	return a.Store.WriteManifest(manifest)
}

func installCommandName(target protocol.ToolTarget) string {
	switch target.Install.Driver {
	case protocol.DriverRelease:
		if target.Install.Release != nil {
			return target.Install.Release.Command
		}
	case protocol.DriverNPM:
		if target.Install.NPM != nil {
			return target.Install.NPM.Command
		}
	case protocol.DriverBrew:
		if target.Install.Brew != nil {
			return target.Install.Brew.Command
		}
	case protocol.DriverSelf:
		if target.Install.Self != nil {
			return target.Install.Self.Command
		}
	}
	return ""
}

func appendUnique(list []string, value string) []string {
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	return append(list, value)
}

// Manager combines probing, policy and application for one target.
type Manager struct {
	Prober  *inventory.Prober
	Policy  Policy
	Applier *Applier
}

func (m *Manager) Probe(ctx context.Context, target protocol.ToolTarget) (inventory.Observation, error) {
	return m.Prober.Probe(ctx, target)
}

func (m *Manager) Check(target protocol.ToolTarget, obs inventory.Observation) error {
	return m.Policy.Check(target, obs)
}

func (m *Manager) Apply(ctx context.Context, target protocol.ToolTarget, obs inventory.Observation) (ApplyResult, error) {
	return m.Applier.Apply(ctx, target, obs)
}

// Inventory builds the sync request inventory from the last summary and the
// local manifest without probing or executing anything.
func (m *Manager) Inventory(ctx context.Context, previous []protocol.InventoryItem, manifest localstate.Manifest) ([]protocol.InventoryItem, error) {
	p := *m.Prober
	p.Previous = previous
	p.Manifest = manifest
	return p.Inventory(ctx)
}
