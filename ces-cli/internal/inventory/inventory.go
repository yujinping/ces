// Package inventory probes locally installed tools without guessing server
// targets. It never scans PATH; it only looks up commands the server named.
package inventory

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/yujinping/ces/ces-cli/internal/localstate"
	"github.com/yujinping/ces/internal/protocol"
)

const (
	OwnerCES     = "ces"
	OwnerRelease = "release"
	OwnerNPM     = "npm"
	OwnerBrew    = "brew"
	OwnerOther   = "other"
)

const (
	defaultTimeout   = 5 * time.Second
	defaultMaxOutput = 64 << 10
)

type Observation struct {
	Found      bool
	Version    string
	Path       string
	RealPath   string
	Owner      string
	Managed    bool
	Unresolved bool
}

type RunOptions struct {
	Timeout   time.Duration
	MaxOutput int64
}

type Output struct {
	Stdout []byte
	Stderr []byte
}

type Runner interface {
	Run(ctx context.Context, argv []string, opts RunOptions) (Output, error)
}

type Prober struct {
	LookPath     func(string) (string, error)
	EvalSymlinks func(string) (string, error)
	Runner       Runner
	Manifest     localstate.Manifest
	Previous     []protocol.InventoryItem
	Timeout      time.Duration
	MaxOutput    int64
}

func (p Prober) lookPath() func(string) (string, error) {
	if p.LookPath != nil {
		return p.LookPath
	}
	return resolveExecutable
}

func (p Prober) evalSymlinks() func(string) (string, error) {
	if p.EvalSymlinks != nil {
		return p.EvalSymlinks
	}
	return filepath.EvalSymlinks
}

func (p Prober) runner() Runner {
	if p.Runner != nil {
		return p.Runner
	}
	return ExecRunner{}
}

// Inventory builds the request inventory from the last successful summary and
// the local manifest. It never scans PATH or executes local commands.
func (p Prober) Inventory(ctx context.Context) ([]protocol.InventoryItem, error) {
	byKey := make(map[string]protocol.InventoryItem, len(p.Previous)+len(p.Manifest.Entries))
	keys := make([]string, 0, len(p.Previous)+len(p.Manifest.Entries))
	put := func(item protocol.InventoryItem) {
		if strings.TrimSpace(item.Kind) == "" || strings.TrimSpace(item.ID) == "" {
			return
		}
		key := item.Kind + "\x00" + item.ID
		if _, ok := byKey[key]; !ok {
			keys = append(keys, key)
		}
		byKey[key] = item
	}
	for _, item := range p.Previous {
		put(item)
	}
	for _, entry := range p.Manifest.Entries {
		put(protocol.InventoryItem{
			Kind:    entry.Kind,
			ID:      entry.ID,
			Version: entry.Version,
			Path:    entry.CommandPath,
			Managed: true,
		})
	}
	sort.Strings(keys)
	items := make([]protocol.InventoryItem, 0, len(keys))
	for _, key := range keys {
		items = append(items, byKey[key])
	}
	return items, nil
}

// Probe locates the command named by target and runs the expected verify argv.
// A missing command is not an error; a failed or oversized verify is.
func (p Prober) Probe(ctx context.Context, target protocol.ToolTarget) (Observation, error) {
	command, err := installCommand(target)
	if err != nil {
		return Observation{}, err
	}
	path, err := p.lookPath()(command)
	if err != nil {
		return Observation{}, nil
	}
	realPath, err := p.evalSymlinks()(path)
	unresolved := false
	if err != nil {
		realPath = path
		unresolved = true
	}
	argv := verifyArgv(target, realPath)
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	maxOutput := p.MaxOutput
	if maxOutput <= 0 {
		maxOutput = defaultMaxOutput
	}
	out, err := p.runner().Run(ctx, argv, RunOptions{Timeout: timeout, MaxOutput: maxOutput})
	if err != nil {
		return Observation{}, err
	}
	managed := manifestMatches(p.Manifest, target.Kind, target.ID, path, realPath)
	owner := classifyOwner(target, path, realPath, managed)
	return Observation{
		Found:      true,
		Version:    firstLine(out.Stdout),
		Path:       path,
		RealPath:   realPath,
		Owner:      owner,
		Managed:    managed,
		Unresolved: unresolved,
	}, nil
}

func installCommand(target protocol.ToolTarget) (string, error) {
	switch target.Install.Driver {
	case protocol.DriverRelease:
		if target.Install.Release == nil || target.Install.Release.Command == "" {
			return "", fmt.Errorf("target %s: missing release command", target.ID)
		}
		return target.Install.Release.Command, nil
	case protocol.DriverNPM:
		if target.Install.NPM == nil || target.Install.NPM.Command == "" {
			return "", fmt.Errorf("target %s: missing npm command", target.ID)
		}
		return target.Install.NPM.Command, nil
	case protocol.DriverBrew:
		if target.Install.Brew == nil || target.Install.Brew.Command == "" {
			return "", fmt.Errorf("target %s: missing brew command", target.ID)
		}
		return target.Install.Brew.Command, nil
	case protocol.DriverSelf:
		if target.Install.Self == nil || target.Install.Self.Command == "" {
			return "", fmt.Errorf("target %s: missing self command", target.ID)
		}
		return target.Install.Self.Command, nil
	default:
		return "", fmt.Errorf("target %s: unsupported driver %q", target.ID, target.Install.Driver)
	}
}

// verifyArgv returns the explicit verify argv verbatim; otherwise it runs the
// resolved command with --version.
func verifyArgv(target protocol.ToolTarget, resolvedPath string) []string {
	if len(target.Verify) > 0 {
		argv := make([]string, len(target.Verify))
		copy(argv, target.Verify)
		return argv
	}
	return []string{resolvedPath, "--version"}
}

func manifestMatches(m localstate.Manifest, kind, id, path, realPath string) bool {
	for _, entry := range m.Entries {
		if entry.Kind != kind || entry.ID != id {
			continue
		}
		commandMatch := samePath(entry.CommandPath, path) || samePath(entry.CommandPath, realPath)
		if !commandMatch {
			continue
		}
		for _, file := range entry.Files {
			if samePath(file, path) || samePath(file, realPath) {
				return true
			}
		}
	}
	return false
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func classifyOwner(target protocol.ToolTarget, path, realPath string, managed bool) string {
	if managed {
		return OwnerCES
	}
	if isBrewPath(path) || isBrewPath(realPath) {
		return OwnerBrew
	}
	if isNPMPath(path) || isNPMPath(realPath) {
		return OwnerNPM
	}
	if isSystemPath(path) || isSystemPath(realPath) {
		return OwnerOther
	}
	return OwnerRelease
}

func isSystemPath(p string) bool {
	dir := filepath.ToSlash(filepath.Dir(p))
	switch dir {
	case "/bin", "/sbin", "/usr/bin", "/usr/sbin", "/usr/local/sbin":
		return true
	}
	return false
}

func isBrewPath(p string) bool {
	p = filepath.ToSlash(p)
	return strings.Contains(p, "/Cellar/") || strings.Contains(p, "/homebrew/") || strings.Contains(p, "/linuxbrew/")
}

func isNPMPath(p string) bool {
	return strings.Contains(filepath.ToSlash(p), "/node_modules/")
}

func firstLine(b []byte) string {
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line != "" {
			return line
		}
	}
	return ""
}

// ExecRunner executes an argv slice directly, without a shell, with a timeout
// and bounded output capture.
type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, argv []string, opts RunOptions) (Output, error) {
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		return Output{}, errors.New("empty command")
	}
	if opts.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}
	maxOut := opts.MaxOutput
	if maxOut <= 0 {
		maxOut = defaultMaxOutput
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	stdout := &limitedBuffer{max: maxOut}
	stderr := &limitedBuffer{max: maxOut}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return Output{}, fmt.Errorf("command %s timed out", filepath.Base(argv[0]))
	}
	if stdout.overflow || stderr.overflow {
		return Output{}, fmt.Errorf("command %s output exceeded limit", filepath.Base(argv[0]))
	}
	out := Output{Stdout: stdout.buf.Bytes(), Stderr: stderr.buf.Bytes()}
	if err != nil {
		return out, fmt.Errorf("command %s failed: %w", filepath.Base(argv[0]), err)
	}
	return out, nil
}

type limitedBuffer struct {
	buf      bytes.Buffer
	max      int64
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if int64(b.buf.Len())+int64(len(p)) > b.max {
		b.overflow = true
		if remaining := b.max - int64(b.buf.Len()); remaining > 0 {
			b.buf.Write(p[:remaining])
		}
		return len(p), nil
	}
	return b.buf.Write(p)
}
