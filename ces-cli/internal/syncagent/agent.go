// Package syncagent orchestrates one ces sync: lock, server state, local
// reconciliation, per-item isolation, reporting and client self-update.
package syncagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/yujinping/ces/ces-cli/internal/config"
	"github.com/yujinping/ces/ces-cli/internal/install"
	"github.com/yujinping/ces/ces-cli/internal/inventory"
	"github.com/yujinping/ces/ces-cli/internal/localstate"
	"github.com/yujinping/ces/ces-cli/internal/selfupdate"
	"github.com/yujinping/ces/internal/protocol"
)

var ErrSyncFailed = errors.New("sync finished with failures")

type Options struct {
	DryRun bool
	JSON   bool
}

type SyncAPI interface {
	Sync(ctx context.Context, req protocol.SyncRequest) (protocol.SyncResponse, error)
	Report(ctx context.Context, req protocol.SyncReportRequest) error
}

type Reconciler interface {
	Inventory(ctx context.Context, previous []protocol.InventoryItem, manifest localstate.Manifest) ([]protocol.InventoryItem, error)
	Probe(ctx context.Context, target protocol.ToolTarget) (inventory.Observation, error)
	Check(target protocol.ToolTarget, obs inventory.Observation) error
	Apply(ctx context.Context, target protocol.ToolTarget, obs inventory.Observation) (install.ApplyResult, error)
}

type RecoveryCleaner interface {
	RecoverPending() error
}

// StatefulUpdater is an optional extension implemented by updaters that need
// the response state ID and the held sync lock guard for this run.
type StatefulUpdater interface {
	UpdateForState(ctx context.Context, update protocol.ClientUpdate, stateID string, guard selfupdate.Guard) (selfupdate.Restart, error)
}

type Agent struct {
	Config      config.Config
	Version     string
	Hostname    string
	OS          string
	Arch        string
	Store       localstate.Store
	Reconciler  Reconciler
	API         SyncAPI
	Updater     selfupdate.Updater
	Tx          RecoveryCleaner
	AcquireLock func() (localstate.Guard, error)
	LookupEnv   func(string) (string, bool)
	Now         func() time.Time
	Random      io.Reader
	Args        []string
	Env         []string
	Stdout      io.Writer
	Stderr      io.Writer
}

func (a Agent) Run(ctx context.Context, opts Options) (Summary, error) {
	summary := Summary{DryRun: opts.DryRun, Results: []Result{}}

	acquire := a.AcquireLock
	if acquire == nil {
		return summary, errors.New("sync agent: missing lock factory")
	}
	guard, err := acquire()
	if err != nil {
		return summary, err
	}
	defer func() {
		if guard != nil {
			_ = guard.Close()
		}
	}()

	if !opts.DryRun && a.Tx != nil {
		if err := a.Tx.RecoverPending(); err != nil {
			return summary, fmt.Errorf("recover previous install: %w", err)
		}
	}

	installID := ""
	if opts.DryRun {
		id, ok, err := a.Store.ReadInstallID()
		if err != nil {
			return summary, err
		}
		if ok {
			installID = id
		}
	} else {
		id, err := a.Store.EnsureInstallID(a.Random)
		if err != nil {
			return summary, err
		}
		installID = id
	}

	// The summary is read only for the request inventory. Cached targets are
	// never used as expected state.
	var previous []protocol.InventoryItem
	if s, ok, err := a.Store.ReadSummary(); err == nil && ok {
		previous = s.Inventory
	} else if err != nil {
		a.logf("warning: ignoring unreadable sync summary: %v", err)
	}
	manifest, err := a.Store.ReadManifest()
	if err != nil {
		a.logf("warning: ignoring unreadable install manifest: %v", err)
		manifest = localstate.Manifest{}
	}
	inv, err := a.Reconciler.Inventory(ctx, previous, manifest)
	if err != nil {
		return summary, err
	}

	req := protocol.SyncRequest{
		APIVersion: protocol.APIVersion,
		DryRun:     opts.DryRun,
		Machine: protocol.MachineInfo{
			InstallID:     installID,
			Name:          a.Config.Machine.Name,
			Hostname:      a.Hostname,
			OS:            a.OS,
			Arch:          a.Arch,
			ClientVersion: a.Version,
		},
		Inventory: inv,
	}
	resp, err := a.API.Sync(ctx, req)
	if err != nil {
		return summary, err
	}
	if err := resp.Validate(opts.DryRun); err != nil {
		return summary, fmt.Errorf("invalid sync response: %w", err)
	}
	summary.StateID = resp.StateID

	var clientResult *Result
	if resp.ClientUpdate != nil {
		cu := resp.ClientUpdate
		if opts.DryRun {
			summary.ClientUpdate = &ClientUpdateResult{Version: cu.Version, Action: "update", Status: "planned"}
		} else if a.markerMatches(resp.StateID, cu.Version) {
			summary.ClientUpdate = &ClientUpdateResult{Version: cu.Version, Action: "updated", Status: "ok"}
			clientResult = &Result{Surface: "client", Kind: "client", ID: "ces", Action: "updated", Status: "ok", To: cu.Version}
		} else if a.Updater == nil {
			failure := errors.New("client update requested but updater is unavailable")
			summary.ClientUpdate = &ClientUpdateResult{Version: cu.Version, Action: "update", Status: "failed", Reason: failure.Error()}
			return summary, a.failClientUpdate(ctx, opts, resp.StateID, cu.Version, failure, summary)
		} else {
			var restart selfupdate.Restart
			var updateErr error
			if su, ok := a.Updater.(StatefulUpdater); ok {
				restart, updateErr = su.UpdateForState(ctx, *cu, resp.StateID, guard)
			} else {
				restart, updateErr = a.Updater.Update(ctx, *cu)
			}
			if errors.Is(updateErr, selfupdate.ErrUpdateLoop) {
				summary.ClientUpdate = &ClientUpdateResult{Version: cu.Version, Action: "updated", Status: "ok"}
				clientResult = &Result{Surface: "client", Kind: "client", ID: "ces", Action: "updated", Status: "ok", To: cu.Version}
			} else if updateErr != nil {
				summary.ClientUpdate = &ClientUpdateResult{Version: cu.Version, Action: "update", Status: "failed", Reason: updateErr.Error()}
				return summary, a.failClientUpdate(ctx, opts, resp.StateID, cu.Version, updateErr, summary)
			} else {
				env := a.Env
				if env == nil {
					env = os.Environ()
				}
				if err := restart.Exec(ctx, a.Args, env); err != nil {
					summary.ClientUpdate = &ClientUpdateResult{Version: cu.Version, Action: "update", Status: "failed", Reason: err.Error()}
					return summary, a.failClientUpdate(ctx, opts, resp.StateID, cu.Version, err, summary)
				}
				// In production Exec replaces the process; a returning Exec means
				// the old process must not continue installing or reporting.
				summary.ClientUpdate = &ClientUpdateResult{Version: cu.Version, Action: "updated", Status: "ok"}
				return summary, nil
			}
		}
	}

	reportResults := make([]Result, 0, len(resp.Tools)+1)
	if clientResult != nil {
		reportResults = append(reportResults, *clientResult)
	}
	for _, target := range resp.Tools {
		res := a.processTarget(ctx, target, opts.DryRun)
		summary.Results = append(summary.Results, res)
		if !opts.DryRun {
			reportResults = append(reportResults, res)
		}
	}

	var reportErr error
	if !opts.DryRun && resp.StateID != "" && len(reportResults) > 0 {
		reportErr = a.report(ctx, resp.StateID, reportResults)
	}
	if !opts.DryRun && reportErr == nil && resp.StateID != "" {
		if err := a.Store.WriteSummary(localstate.Summary{
			StateID:   resp.StateID,
			Results:   toProtocolResults(summary.Results),
			Inventory: inv,
			UpdatedAt: a.now(),
		}); err != nil {
			return summary, fmt.Errorf("write sync summary: %w", err)
		}
	}
	if err := a.emit(opts, summary); err != nil {
		return summary, err
	}
	if reportErr != nil {
		return summary, fmt.Errorf("report sync results: %w", reportErr)
	}
	if failed := countProblems(summary.Results); failed > 0 {
		return summary, fmt.Errorf("%w: %d item(s) failed or blocked", ErrSyncFailed, failed)
	}
	return summary, nil
}

func (a Agent) failClientUpdate(ctx context.Context, opts Options, stateID, version string, cause error, summary Summary) error {
	if stateID != "" {
		failed := Result{Surface: "client", Kind: "client", ID: "ces", Action: "update", Status: "failed", To: version, Reason: cause.Error()}
		if err := a.report(ctx, stateID, []Result{failed}); err != nil {
			return fmt.Errorf("client update failed: %v; report failed: %w", cause, err)
		}
	}
	_ = a.emit(opts, summary)
	return fmt.Errorf("client update failed: %w", cause)
}

func (a Agent) markerMatches(stateID, version string) bool {
	lookup := a.LookupEnv
	if lookup == nil {
		lookup = os.LookupEnv
	}
	value, ok := lookup(selfupdate.MarkerEnvKey)
	if !ok {
		return false
	}
	st, ver, valid := selfupdate.ParseMarker(value)
	return valid && st == stateID && ver == version
}

func (a Agent) processTarget(ctx context.Context, target protocol.ToolTarget, dryRun bool) (result Result) {
	result = Result{Surface: "tool", Kind: target.Kind, ID: target.ID, Action: "reconcile", Status: "failed", To: target.Version}
	defer func() {
		if r := recover(); r != nil {
			result.Status = "failed"
			result.Action = "reconcile"
			result.Reason = fmt.Sprintf("panic: %v", r)
		}
	}()
	target = a.applyLocalOverrides(target)
	if target.Blocked != "" {
		result.Action = "blocked"
		result.Status = "blocked"
		result.Reason = target.Blocked
		return result
	}
	obs, err := a.Reconciler.Probe(ctx, target)
	if err != nil {
		result.Action = "probe"
		result.Reason = err.Error()
		return result
	}
	result.From = obs.Version
	if obs.Found && versionsMatch(obs.Version, target.Version) {
		result.Action = "unchanged"
		result.Status = "ok"
		return result
	}
	if err := a.Reconciler.Check(target, obs); err != nil {
		if install.IsBlocked(err) {
			result.Action = "blocked"
			result.Status = "blocked"
		} else {
			result.Action = "check"
		}
		result.Reason = err.Error()
		return result
	}
	if dryRun {
		result.Action = plannedAction(obs, target.Version)
		result.Status = "planned"
		return result
	}
	applied, err := a.Reconciler.Apply(ctx, target, obs)
	if err != nil {
		if install.IsBlocked(err) {
			result.Action = "blocked"
			result.Status = "blocked"
		} else {
			result.Action = "install"
		}
		result.Reason = err.Error()
		return result
	}
	result.Status = "ok"
	result.Action = applied.Action
	if result.Action == "" {
		result.Action = "installed"
	}
	if applied.From != "" {
		result.From = applied.From
	}
	result.To = target.Version
	return result
}

func (a Agent) applyLocalOverrides(target protocol.ToolTarget) protocol.ToolTarget {
	if target.Kind != "tool" || a.Config.Tools.Dir == "" || target.Install.Driver != protocol.DriverRelease || target.Install.Release == nil {
		return target
	}
	release := *target.Install.Release
	release.Dir = a.Config.Tools.Dir
	target.Install.Release = &release
	if len(target.Verify) > 0 && target.Verify[0] == release.Command {
		verify := append([]string(nil), target.Verify...)
		verify[0] = filepath.Join(release.Dir, release.Command)
		target.Verify = verify
	}
	return target
}

func (a Agent) report(ctx context.Context, stateID string, results []Result) error {
	req := protocol.SyncReportRequest{
		APIVersion: protocol.APIVersion,
		StateID:    stateID,
		Results:    make([]protocol.SyncResult, 0, len(results)),
	}
	for _, r := range results {
		req.Results = append(req.Results, r.toProtocol())
	}
	return a.API.Report(ctx, req)
}

func (a Agent) emit(opts Options, summary Summary) error {
	if a.Stdout == nil {
		return nil
	}
	if opts.JSON {
		data, err := json.MarshalIndent(summary, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(a.Stdout, string(data))
		return err
	}
	for _, r := range summary.Results {
		switch r.Status {
		case "ok":
			if r.Action == "unchanged" {
				fmt.Fprintf(a.Stdout, "%s %s unchanged (%s)\n", r.Kind, r.ID, r.To)
			} else if r.From != "" {
				fmt.Fprintf(a.Stdout, "%s %s %s %s -> %s\n", r.Kind, r.ID, r.Action, r.From, r.To)
			} else {
				fmt.Fprintf(a.Stdout, "%s %s %s %s\n", r.Kind, r.ID, r.Action, r.To)
			}
		case "planned":
			if r.From != "" {
				fmt.Fprintf(a.Stdout, "dry-run: %s %s %s %s -> %s\n", r.Kind, r.ID, r.Action, r.From, r.To)
			} else {
				fmt.Fprintf(a.Stdout, "dry-run: %s %s %s %s\n", r.Kind, r.ID, r.Action, r.To)
			}
		case "blocked":
			fmt.Fprintf(a.Stdout, "%s %s blocked: %s\n", r.Kind, r.ID, r.Reason)
		default:
			fmt.Fprintf(a.Stdout, "%s %s failed: %s\n", r.Kind, r.ID, r.Reason)
		}
	}
	if summary.ClientUpdate != nil {
		fmt.Fprintf(a.Stdout, "client update %s: %s\n", summary.ClientUpdate.Version, summary.ClientUpdate.Status)
	}
	return nil
}

func (a Agent) logf(format string, args ...any) {
	if a.Stderr != nil {
		fmt.Fprintf(a.Stderr, format+"\n", args...)
	}
}

func (a Agent) now() time.Time {
	if a.Now != nil {
		return a.Now().UTC()
	}
	return time.Now().UTC()
}

func toProtocolResults(results []Result) []protocol.SyncResult {
	out := make([]protocol.SyncResult, 0, len(results))
	for _, r := range results {
		out = append(out, r.toProtocol())
	}
	return out
}

func countProblems(results []Result) int {
	n := 0
	for _, r := range results {
		if r.Status != "ok" && r.Status != "planned" {
			n++
		}
	}
	return n
}
