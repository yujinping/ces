// Package app is the thin command layer: parse arguments, load config, call
// syncagent and map errors to exit codes. Commands are limited to init, sync
// and version.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/yujinping/ces/ces-cli/internal/api"
	"github.com/yujinping/ces/ces-cli/internal/config"
	"github.com/yujinping/ces/ces-cli/internal/install"
	"github.com/yujinping/ces/ces-cli/internal/inventory"
	"github.com/yujinping/ces/ces-cli/internal/localstate"
	"github.com/yujinping/ces/ces-cli/internal/selfupdate"
	"github.com/yujinping/ces/ces-cli/internal/syncagent"
)

// Dependencies are the process-level inputs injected by main and tests.
type Dependencies struct {
	Stdout    io.Writer
	Stderr    io.Writer
	LookupEnv func(string) (string, bool)
	HomeDir   func() (string, error)
	Version   string
}

func (d Dependencies) withDefaults() Dependencies {
	if d.Stdout == nil {
		d.Stdout = os.Stdout
	}
	if d.Stderr == nil {
		d.Stderr = os.Stderr
	}
	if d.LookupEnv == nil {
		d.LookupEnv = os.LookupEnv
	}
	if d.HomeDir == nil {
		d.HomeDir = os.UserHomeDir
	}
	if d.Version == "" {
		d.Version = "dev"
	}
	return d
}

// Run executes one ces command and returns the process exit code:
// 0 on success, 1 for runtime/sync failures, 2 for argument or config errors.
func Run(ctx context.Context, args []string, deps Dependencies) int {
	deps = deps.withDefaults()
	if len(args) == 0 {
		return usageError(deps, "missing command")
	}
	switch args[0] {
	case "version":
		return runVersion(args[1:], deps)
	case "init":
		return runInit(args[1:], deps)
	case "sync":
		return runSync(ctx, args[1:], deps)
	default:
		return usageError(deps, "unknown command")
	}
}

func usageError(deps Dependencies, msg string) int {
	fmt.Fprintf(deps.Stderr, "ces: %s\n", msg)
	return 2
}

func runtimeError(deps Dependencies, msg string, err error) int {
	fmt.Fprintf(deps.Stderr, "ces: %s: %v\n", msg, err)
	return 1
}

func runVersion(args []string, deps Dependencies) int {
	if len(args) > 0 {
		return usageError(deps, "version takes no arguments")
	}
	fmt.Fprintf(deps.Stdout, "ces %s\n", deps.Version)
	return 0
}

type initArgs struct {
	server  string
	token   string
	machine string
	force   bool
}

func parseInitArgs(args []string) (initArgs, error) {
	var out initArgs
	seen := make(map[string]bool, 4)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--server", "--token", "--machine":
			if seen[arg] {
				return initArgs{}, fmt.Errorf("duplicate flag %s", arg)
			}
			seen[arg] = true
			if i+1 >= len(args) {
				return initArgs{}, fmt.Errorf("flag %s requires a value", arg)
			}
			i++
			switch arg {
			case "--server":
				out.server = args[i]
			case "--token":
				out.token = args[i]
			case "--machine":
				out.machine = args[i]
			}
		case "--force":
			if seen[arg] {
				return initArgs{}, errors.New("duplicate flag --force")
			}
			seen[arg] = true
			out.force = true
		default:
			return initArgs{}, unexpectedArgError(arg, "init")
		}
	}
	if strings.TrimSpace(out.server) == "" {
		return initArgs{}, errors.New("--server is required")
	}
	if strings.TrimSpace(out.token) == "" {
		return initArgs{}, errors.New("--token is required")
	}
	return out, nil
}

func runInit(args []string, deps Dependencies) int {
	opts, err := parseInitArgs(args)
	if err != nil {
		return usageError(deps, err.Error())
	}
	cfg := config.Config{
		Server: config.ServerConfig{
			URL:   strings.TrimSpace(opts.server),
			Token: strings.TrimSpace(opts.token),
		},
		Machine: config.MachineConfig{Name: strings.TrimSpace(opts.machine)},
	}
	if err := cfg.Validate(); err != nil {
		return usageError(deps, err.Error())
	}
	cfgPath, err := configPath(deps)
	if err != nil {
		return usageError(deps, err.Error())
	}
	if opts.force {
		dir := filepath.Dir(cfgPath)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return runtimeError(deps, "create config directory", err)
		}
		guard, err := localstate.Acquire(dir)
		if err != nil {
			return runtimeError(deps, "acquire config lock", err)
		}
		defer func() { _ = guard.Close() }()
	}
	if err := config.WriteNew(cfgPath, cfg, opts.force); err != nil {
		if errors.Is(err, config.ErrConfigExists) {
			return usageError(deps, "config already exists; use --force to overwrite")
		}
		return runtimeError(deps, "write config", err)
	}
	fmt.Fprintf(deps.Stdout, "config written to %s\n", cfgPath)
	return 0
}

type syncArgs struct {
	dryRun bool
	json   bool
}

func parseSyncArgs(args []string) (syncArgs, error) {
	var out syncArgs
	for _, arg := range args {
		switch arg {
		case "--dry-run":
			if out.dryRun {
				return syncArgs{}, errors.New("duplicate flag --dry-run")
			}
			out.dryRun = true
		case "--json":
			if out.json {
				return syncArgs{}, errors.New("duplicate flag --json")
			}
			out.json = true
		default:
			return syncArgs{}, unexpectedArgError(arg, "sync")
		}
	}
	return out, nil
}

func runSync(ctx context.Context, args []string, deps Dependencies) int {
	opts, err := parseSyncArgs(args)
	if err != nil {
		return usageError(deps, err.Error())
	}
	cfgPath, stateDir, cacheDir, err := resolveDirs(deps)
	if err != nil {
		return usageError(deps, err.Error())
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return usageError(deps, "load config: "+redact(err.Error(), ""))
	}
	serverURL, err := url.Parse(cfg.Server.URL)
	if err != nil {
		return usageError(deps, "invalid server url")
	}

	store := localstate.Store{Dir: stateDir}
	blobs := install.NewBlobStore(cacheDir)
	tx := install.NewFileTransaction(stateDir)
	prober := &inventory.Prober{}
	manager := &install.Manager{
		Prober: prober,
		Policy: install.Policy{},
		Applier: &install.Applier{
			Blobs: blobs,
			Tx:    tx,
			Store: store,
		},
	}
	client := &api.Client{BaseURL: serverURL, Token: cfg.Server.Token}
	updater := &selfupdate.FileUpdater{
		Blobs:     blobs,
		Tx:        tx,
		LookupEnv: deps.LookupEnv,
	}
	hostname, _ := os.Hostname()

	agent := syncagent.Agent{
		Config:     cfg,
		Version:    deps.Version,
		Hostname:   hostname,
		OS:         runtime.GOOS,
		Arch:       runtime.GOARCH,
		Store:      store,
		Reconciler: manager,
		API:        client,
		Updater:    updater,
		Tx:         tx,
		AcquireLock: func() (localstate.Guard, error) {
			return localstate.Acquire(filepath.Dir(cfgPath))
		},
		LookupEnv: deps.LookupEnv,
		Args:      append([]string(nil), os.Args...),
		Env:       os.Environ(),
		Stdout:    deps.Stdout,
		Stderr:    deps.Stderr,
	}
	if _, err := agent.Run(ctx, syncagent.Options{DryRun: opts.dryRun, JSON: opts.json}); err != nil {
		fmt.Fprintf(deps.Stderr, "ces: %s\n", redact(err.Error(), cfg.Server.Token))
		return 1
	}
	return 0
}

func configPath(deps Dependencies) (string, error) {
	home, err := deps.HomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return config.DefaultPath(deps.LookupEnv, home)
}

func resolveDirs(deps Dependencies) (cfgPath, stateDir, cacheDir string, err error) {
	home, err := deps.HomeDir()
	if err != nil {
		return "", "", "", fmt.Errorf("resolve home directory: %w", err)
	}
	cfgPath, err = config.DefaultPath(deps.LookupEnv, home)
	if err != nil {
		return "", "", "", err
	}
	stateDir, err = localstate.StateDir(deps.LookupEnv, home)
	if err != nil {
		return "", "", "", err
	}
	cacheDir, err = localstate.CacheDir(deps.LookupEnv, home)
	if err != nil {
		return "", "", "", err
	}
	return cfgPath, stateDir, cacheDir, nil
}

// describeFlag returns arg only when it is a safe, recognizable flag name so
// error messages never echo arbitrary values such as a mistyped token.
func describeFlag(arg string) string {
	if len(arg) < 3 || len(arg) > 40 || !strings.HasPrefix(arg, "--") {
		return ""
	}
	for _, r := range arg[2:] {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return ""
		}
	}
	return arg
}

func unexpectedArgError(arg, command string) error {
	if name := describeFlag(arg); name != "" {
		return fmt.Errorf("unknown flag %s for %s", name, command)
	}
	return fmt.Errorf("unexpected argument for %s", command)
}

var tokenAssignmentRe = regexp.MustCompile(`(?i)(token\s*=\s*)("[^"]*"|'[^']*'|\S+)`)

// redact removes the configured token and any quoted token assignment from
// text destined for stderr.
func redact(text, token string) string {
	if token != "" {
		text = strings.ReplaceAll(text, token, "[redacted]")
	}
	return tokenAssignmentRe.ReplaceAllString(text, `${1}"[redacted]"`)
}
