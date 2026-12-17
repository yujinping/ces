package syncagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yujinping/ces/ces-cli/internal/config"
	"github.com/yujinping/ces/ces-cli/internal/install"
	"github.com/yujinping/ces/ces-cli/internal/inventory"
	"github.com/yujinping/ces/ces-cli/internal/localstate"
	"github.com/yujinping/ces/ces-cli/internal/selfupdate"
	"github.com/yujinping/ces/internal/protocol"
)

type fakeAPI struct {
	syncCalls   int
	syncReq     protocol.SyncRequest
	syncResp    protocol.SyncResponse
	syncErr     error
	reportCalls int
	reportReq   protocol.SyncReportRequest
	reportErr   error
}

func (f *fakeAPI) Sync(ctx context.Context, req protocol.SyncRequest) (protocol.SyncResponse, error) {
	f.syncCalls++
	f.syncReq = req
	return f.syncResp, f.syncErr
}

func (f *fakeAPI) Report(ctx context.Context, req protocol.SyncReportRequest) error {
	f.reportCalls++
	f.reportReq = req
	return f.reportErr
}

type fakeReconciler struct {
	inventory    []protocol.InventoryItem
	obs          map[string]inventory.Observation
	probeErr     map[string]error
	checkErr     map[string]error
	applyErr     map[string]error
	applyResult  map[string]install.ApplyResult
	panicOnApply map[string]bool
	probeCalls   int
	checkCalls   int
	applyCalls   int
	applyOrder   []string
	inventoryErr error
	probeTarget  protocol.ToolTarget
}

func (f *fakeReconciler) Inventory(ctx context.Context, previous []protocol.InventoryItem, manifest localstate.Manifest) ([]protocol.InventoryItem, error) {
	if f.inventoryErr != nil {
		return nil, f.inventoryErr
	}
	return f.inventory, nil
}

func (f *fakeReconciler) Probe(ctx context.Context, target protocol.ToolTarget) (inventory.Observation, error) {
	f.probeCalls++
	f.probeTarget = target
	if err := f.probeErr[target.ID]; err != nil {
		return inventory.Observation{}, err
	}
	obs, ok := f.obs[target.ID]
	if !ok {
		return inventory.Observation{}, nil
	}
	return obs, nil
}

func (f *fakeReconciler) Check(target protocol.ToolTarget, obs inventory.Observation) error {
	f.checkCalls++
	return f.checkErr[target.ID]
}

func (f *fakeReconciler) Apply(ctx context.Context, target protocol.ToolTarget, obs inventory.Observation) (install.ApplyResult, error) {
	if f.panicOnApply[target.ID] {
		panic("boom")
	}
	f.applyCalls++
	f.applyOrder = append(f.applyOrder, target.ID)
	if err := f.applyErr[target.ID]; err != nil {
		return install.ApplyResult{}, err
	}
	if res, ok := f.applyResult[target.ID]; ok {
		return res, nil
	}
	return install.ApplyResult{Action: "installed", To: target.Version}, nil
}

type fakeGuard struct {
	closed bool
}

func (g *fakeGuard) Close() error              { g.closed = true; return nil }
func (g *fakeGuard) KeepAcrossExec() error     { return nil }
func (g *fakeGuard) RestoreCloseOnExec() error { return nil }

type fakeRestart struct {
	calls int
	argv  []string
	env   []string
	err   error
}

func (r *fakeRestart) Exec(ctx context.Context, argv, env []string) error {
	r.calls++
	r.argv = append([]string(nil), argv...)
	r.env = append([]string(nil), env...)
	return r.err
}

type fakeUpdater struct {
	calls   int
	update  protocol.ClientUpdate
	restart selfupdate.Restart
	err     error
}

func (u *fakeUpdater) Update(ctx context.Context, update protocol.ClientUpdate) (selfupdate.Restart, error) {
	u.calls++
	u.update = update
	return u.restart, u.err
}

type statefulUpdater struct {
	fakeUpdater
	stateID string
	guard   selfupdate.Guard
}

func (u *statefulUpdater) UpdateForState(ctx context.Context, update protocol.ClientUpdate, stateID string, guard selfupdate.Guard) (selfupdate.Restart, error) {
	u.calls++
	u.update = update
	u.stateID = stateID
	u.guard = guard
	return u.restart, u.err
}

func releaseTarget(id, version string) protocol.ToolTarget {
	return protocol.ToolTarget{
		Kind: "tool", ID: id, Version: version,
		Install: protocol.InstallSpec{
			Driver: protocol.DriverRelease,
			Release: &protocol.ReleaseSpec{
				Artifact: protocol.Artifact{URL: "http://example.com/" + id, SHA256: strings.Repeat("a", 64), Size: 100},
				Command:  id,
				Dir:      "/tmp/tools",
			},
		},
	}
}

func newTestAgent(t *testing.T, api *fakeAPI, rec *fakeReconciler) (*Agent, *fakeGuard, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	stateDir := filepath.Join(t.TempDir(), "state")
	store := localstate.Store{Dir: stateDir}
	guard := &fakeGuard{}
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	agent := &Agent{
		Config:     config.Config{Server: config.ServerConfig{URL: "https://ces.example.com", Token: "secret-token"}},
		Version:    "0.8.0",
		Hostname:   "mbp.local",
		OS:         "darwin",
		Arch:       "amd64",
		Store:      store,
		Reconciler: rec,
		API:        api,
		Updater:    &fakeUpdater{},
		AcquireLock: func() (localstate.Guard, error) {
			return guard, nil
		},
		LookupEnv: func(string) (string, bool) { return "", false },
		Now:       func() time.Time { return time.Unix(5000, 0).UTC() },
		Args:      []string{"ces", "sync"},
		Stdout:    stdout,
		Stderr:    stderr,
	}
	return agent, guard, stdout, stderr
}

func TestRunInstallsWithEmptyInventory(t *testing.T) {
	api := &fakeAPI{syncResp: protocol.SyncResponse{
		APIVersion: 1, StateID: "st_1", Tools: []protocol.ToolTarget{releaseTarget("codex", "1.2.3")},
	}}
	rec := &fakeReconciler{}
	agent, _, _, _ := newTestAgent(t, api, rec)

	summary, err := agent.Run(context.Background(), Options{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if api.syncCalls != 1 || api.reportCalls != 1 {
		t.Fatalf("sync=%d report=%d", api.syncCalls, api.reportCalls)
	}
	if len(api.syncReq.Inventory) != 0 {
		t.Fatalf("inventory = %+v, want empty", api.syncReq.Inventory)
	}
	if rec.applyCalls != 1 {
		t.Fatalf("applyCalls = %d", rec.applyCalls)
	}
	if summary.StateID != "st_1" || len(summary.Results) != 1 {
		t.Fatalf("summary = %+v", summary)
	}
	r := summary.Results[0]
	if r.Surface != "tool" || r.Kind != "tool" || r.ID != "codex" || r.Status != "ok" || r.Action != "installed" {
		t.Fatalf("result = %+v", r)
	}
	if api.reportReq.StateID != "st_1" || len(api.reportReq.Results) != 1 {
		t.Fatalf("report = %+v", api.reportReq)
	}
	// install id created and summary persisted.
	id, ok, err := agent.Store.ReadInstallID()
	if err != nil || !ok || id == "" {
		t.Fatalf("install id = %q, %v, %v", id, ok, err)
	}
	if _, ok, err := agent.Store.ReadSummary(); err != nil || !ok {
		t.Fatalf("summary not written: %v %v", ok, err)
	}
	if api.syncReq.Machine.InstallID != id {
		t.Fatalf("request install id = %q, want %q", api.syncReq.Machine.InstallID, id)
	}
	if api.syncReq.Machine.ClientVersion != "0.8.0" || api.syncReq.Machine.OS != "darwin" {
		t.Fatalf("machine info = %+v", api.syncReq.Machine)
	}
}

func TestRunAppliesLocalToolsDirectoryOverride(t *testing.T) {
	target := releaseTarget("codex", "1.2.3")
	target.Verify = []string{"codex", "--version"}
	api := &fakeAPI{syncResp: protocol.SyncResponse{
		APIVersion: 1, StateID: "st_1", Tools: []protocol.ToolTarget{target},
	}}
	rec := &fakeReconciler{}
	agent, _, _, _ := newTestAgent(t, api, rec)
	agent.Config.Tools.Dir = "/home/user/.local/bin"

	if _, err := agent.Run(context.Background(), Options{}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if rec.probeTarget.Install.Release == nil {
		t.Fatal("release target missing")
	}
	if got := rec.probeTarget.Install.Release.Dir; got != "/home/user/.local/bin" {
		t.Fatalf("release dir = %q, want local override", got)
	}
	if got := rec.probeTarget.Verify[0]; got != "/home/user/.local/bin/codex" {
		t.Fatalf("verify executable = %q, want overridden command path", got)
	}
}

func TestRunSkipsMatchingAndReports(t *testing.T) {
	api := &fakeAPI{syncResp: protocol.SyncResponse{
		APIVersion: 1, StateID: "st_1", Tools: []protocol.ToolTarget{releaseTarget("codex", "1.2.3")},
	}}
	rec := &fakeReconciler{obs: map[string]inventory.Observation{
		"codex": {Found: true, Version: "1.2.3", Owner: inventory.OwnerCES, Managed: true},
	}}
	agent, _, _, _ := newTestAgent(t, api, rec)
	summary, err := agent.Run(context.Background(), Options{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if rec.applyCalls != 0 {
		t.Fatalf("applyCalls = %d, want 0", rec.applyCalls)
	}
	if len(summary.Results) != 1 || summary.Results[0].Action != "unchanged" || summary.Results[0].Status != "ok" {
		t.Fatalf("results = %+v", summary.Results)
	}
	if api.reportCalls != 1 {
		t.Fatalf("reportCalls = %d, want 1", api.reportCalls)
	}
}

func TestRunUpgradeAndDowngrade(t *testing.T) {
	api := &fakeAPI{syncResp: protocol.SyncResponse{
		APIVersion: 1, StateID: "st_1", Tools: []protocol.ToolTarget{
			releaseTarget("up", "2.0.0"),
			releaseTarget("down", "1.0.0"),
		},
	}}
	rec := &fakeReconciler{
		obs: map[string]inventory.Observation{
			"up":   {Found: true, Version: "1.0.0"},
			"down": {Found: true, Version: "2.0.0"},
		},
		applyResult: map[string]install.ApplyResult{
			"up":   {Action: "upgraded", From: "1.0.0", To: "2.0.0"},
			"down": {Action: "downgraded", From: "2.0.0", To: "1.0.0"},
		},
	}
	agent, _, _, _ := newTestAgent(t, api, rec)
	summary, err := agent.Run(context.Background(), Options{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if summary.Results[0].Action != "upgraded" || summary.Results[1].Action != "downgraded" {
		t.Fatalf("results = %+v", summary.Results)
	}
	if rec.applyCalls != 2 {
		t.Fatalf("applyCalls = %d", rec.applyCalls)
	}
}

func TestRunBlockedAndSuccessBothReported(t *testing.T) {
	blocked := releaseTarget("a", "1.0.0")
	blocked.Blocked = "no asset for platform"
	policyBlocked := releaseTarget("b", "1.0.0")
	api := &fakeAPI{syncResp: protocol.SyncResponse{
		APIVersion: 1, StateID: "st_1", Tools: []protocol.ToolTarget{blocked, policyBlocked, releaseTarget("c", "1.0.0")},
	}}
	rec := &fakeReconciler{
		checkErr: map[string]error{"b": &install.BlockedError{Reason: "read-only dir"}},
	}
	agent, _, _, _ := newTestAgent(t, api, rec)
	summary, err := agent.Run(context.Background(), Options{})
	if err == nil {
		t.Fatal("Run() = nil error, want failure")
	}
	if rec.applyCalls != 1 {
		t.Fatalf("applyCalls = %d, want 1", rec.applyCalls)
	}
	if api.reportCalls != 1 || len(api.reportReq.Results) != 3 {
		t.Fatalf("report = %+v", api.reportReq)
	}
	statuses := map[string]string{}
	for _, r := range summary.Results {
		statuses[r.ID] = r.Status
	}
	if statuses["a"] != "blocked" || statuses["b"] != "blocked" || statuses["c"] != "ok" {
		t.Fatalf("statuses = %v", statuses)
	}
}

func TestRunDriverErrorContinues(t *testing.T) {
	api := &fakeAPI{syncResp: protocol.SyncResponse{
		APIVersion: 1, StateID: "st_1", Tools: []protocol.ToolTarget{
			releaseTarget("a", "1.0.0"),
			releaseTarget("b", "1.0.0"),
		},
	}}
	rec := &fakeReconciler{applyErr: map[string]error{"a": errors.New("download failed")}}
	agent, _, _, _ := newTestAgent(t, api, rec)
	summary, err := agent.Run(context.Background(), Options{})
	if err == nil {
		t.Fatal("Run() = nil error, want failure")
	}
	if rec.applyCalls != 2 {
		t.Fatalf("applyCalls = %d, want 2 (second item must still run)", rec.applyCalls)
	}
	if len(summary.Results) != 2 || summary.Results[0].Status != "failed" || summary.Results[1].Status != "ok" {
		t.Fatalf("results = %+v", summary.Results)
	}
	if api.reportCalls != 1 || len(api.reportReq.Results) != 2 {
		t.Fatalf("report = %+v", api.reportReq)
	}
}

func TestRunPanicIsolatedPerItem(t *testing.T) {
	api := &fakeAPI{syncResp: protocol.SyncResponse{
		APIVersion: 1, StateID: "st_1", Tools: []protocol.ToolTarget{
			releaseTarget("a", "1.0.0"),
			releaseTarget("b", "1.0.0"),
		},
	}}
	rec := &fakeReconciler{panicOnApply: map[string]bool{"a": true}}
	agent, _, _, _ := newTestAgent(t, api, rec)
	summary, err := agent.Run(context.Background(), Options{})
	if err == nil {
		t.Fatal("Run() = nil error, want failure")
	}
	if len(summary.Results) != 2 || summary.Results[0].Status != "failed" || summary.Results[1].Status != "ok" {
		t.Fatalf("results = %+v", summary.Results)
	}
	if !strings.Contains(summary.Results[0].Reason, "panic") {
		t.Fatalf("panic reason = %q", summary.Results[0].Reason)
	}
}

func TestRunReportFailureReturnsError(t *testing.T) {
	api := &fakeAPI{
		syncResp:  protocol.SyncResponse{APIVersion: 1, StateID: "st_1", Tools: []protocol.ToolTarget{releaseTarget("a", "1.0.0")}},
		reportErr: errors.New("report rejected"),
	}
	agent, _, _, _ := newTestAgent(t, api, &fakeReconciler{})
	_, err := agent.Run(context.Background(), Options{})
	if err == nil {
		t.Fatal("Run() = nil error, want report failure")
	}
	if _, ok, _ := agent.Store.ReadSummary(); ok {
		t.Fatal("summary written despite report failure")
	}
}

func TestRunAPIFailureDoesNotApply(t *testing.T) {
	for name, resp := range map[string]protocol.SyncResponse{
		"missing state id": {APIVersion: 1, Tools: []protocol.ToolTarget{releaseTarget("a", "1.0.0")}},
		"wrong version":    {APIVersion: 2, StateID: "st", Tools: []protocol.ToolTarget{releaseTarget("a", "1.0.0")}},
	} {
		t.Run(name, func(t *testing.T) {
			api := &fakeAPI{syncResp: resp}
			rec := &fakeReconciler{}
			agent, _, _, _ := newTestAgent(t, api, rec)
			if _, err := agent.Run(context.Background(), Options{}); err == nil {
				t.Fatal("Run() = nil error")
			}
			if rec.probeCalls != 0 || rec.applyCalls != 0 || api.reportCalls != 0 {
				t.Fatalf("probe=%d apply=%d report=%d, want 0", rec.probeCalls, rec.applyCalls, api.reportCalls)
			}
		})
	}
	t.Run("api error", func(t *testing.T) {
		api := &fakeAPI{syncErr: errors.New("timeout")}
		rec := &fakeReconciler{}
		agent, _, _, _ := newTestAgent(t, api, rec)
		if _, err := agent.Run(context.Background(), Options{}); err == nil {
			t.Fatal("Run() = nil error")
		}
		if rec.probeCalls != 0 || rec.applyCalls != 0 || api.reportCalls != 0 {
			t.Fatalf("probe=%d apply=%d report=%d, want 0", rec.probeCalls, rec.applyCalls, api.reportCalls)
		}
	})
}

func TestRunDryRunNoSideEffects(t *testing.T) {
	upd := &fakeUpdater{}
	api := &fakeAPI{syncResp: protocol.SyncResponse{
		APIVersion: 1, Tools: []protocol.ToolTarget{
			releaseTarget("up", "2.0.0"),
			releaseTarget("fresh", "1.0.0"),
			func() protocol.ToolTarget {
				tg := releaseTarget("blocked", "1.0.0")
				tg.Blocked = "no platform asset"
				return tg
			}(),
		},
		ClientUpdate: &protocol.ClientUpdate{
			Version:  "0.9.0",
			Artifact: protocol.Artifact{URL: "http://example.com/ces", SHA256: strings.Repeat("a", 64), Size: 10},
		},
	}}
	rec := &fakeReconciler{obs: map[string]inventory.Observation{
		"up": {Found: true, Version: "1.0.0"},
	}}
	agent, _, stdout, _ := newTestAgent(t, api, rec)
	agent.Updater = upd
	stateDir := agent.Store.Dir

	summary, err := agent.Run(context.Background(), Options{DryRun: true, JSON: true})
	if err == nil {
		t.Fatal("Run() = nil error, want failure due to blocked item")
	}
	if upd.calls != 0 || rec.applyCalls != 0 || api.reportCalls != 0 {
		t.Fatalf("updater=%d apply=%d report=%d, want 0", upd.calls, rec.applyCalls, api.reportCalls)
	}
	// No install id, summary or state dir created.
	if _, err := os.Stat(filepath.Join(stateDir, "install_id")); !os.IsNotExist(err) {
		t.Fatal("dry-run created install_id")
	}
	if _, err := os.Stat(filepath.Join(stateDir, "summary.json")); !os.IsNotExist(err) {
		t.Fatal("dry-run created summary")
	}
	if _, err := os.Stat(stateDir); !os.IsNotExist(err) {
		t.Fatal("dry-run created state dir")
	}
	if summary.ClientUpdate == nil || summary.ClientUpdate.Status != "planned" {
		t.Fatalf("client update summary = %+v", summary.ClientUpdate)
	}
	var decoded Summary
	if err := json.Unmarshal(stdout.Bytes(), &decoded); err != nil {
		t.Fatalf("dry-run json invalid: %v\n%s", err, stdout.String())
	}
	if !decoded.DryRun || len(decoded.Results) != 3 {
		t.Fatalf("decoded = %+v", decoded)
	}
	statuses := map[string]string{}
	for _, r := range decoded.Results {
		statuses[r.ID] = r.Status
	}
	if statuses["up"] != "planned" || statuses["fresh"] != "planned" || statuses["blocked"] != "blocked" {
		t.Fatalf("statuses = %v", statuses)
	}
}

func TestRunLockBusyStopsBeforeAPI(t *testing.T) {
	api := &fakeAPI{}
	rec := &fakeReconciler{}
	agent, _, _, _ := newTestAgent(t, api, rec)
	agent.AcquireLock = func() (localstate.Guard, error) { return nil, localstate.ErrSyncBusy }
	_, err := agent.Run(context.Background(), Options{})
	if !errors.Is(err, localstate.ErrSyncBusy) {
		t.Fatalf("Run() = %v, want ErrSyncBusy", err)
	}
	if api.syncCalls != 0 || rec.probeCalls != 0 {
		t.Fatalf("sync=%d probe=%d, want 0", api.syncCalls, rec.probeCalls)
	}
	if _, err := os.Stat(filepath.Join(agent.Store.Dir, "install_id")); !os.IsNotExist(err) {
		t.Fatal("lock busy modified install_id")
	}
}

func TestRunClientUpdateExecStopsOldProcess(t *testing.T) {
	restart := &fakeRestart{}
	updater := &fakeUpdater{restart: restart}
	api := &fakeAPI{syncResp: protocol.SyncResponse{
		APIVersion: 1, StateID: "st_1",
		Tools:        []protocol.ToolTarget{releaseTarget("codex", "1.0.0")},
		ClientUpdate: &protocol.ClientUpdate{Version: "0.9.0", Artifact: protocol.Artifact{URL: "http://x/ces", SHA256: strings.Repeat("b", 64)}},
	}}
	rec := &fakeReconciler{}
	agent, _, _, _ := newTestAgent(t, api, rec)
	agent.Updater = updater
	summary, err := agent.Run(context.Background(), Options{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if updater.calls != 1 || restart.calls != 1 {
		t.Fatalf("updater calls=%d restart calls=%d", updater.calls, restart.calls)
	}
	if rec.probeCalls != 0 || rec.applyCalls != 0 || api.reportCalls != 0 {
		t.Fatalf("old process continued: probe=%d apply=%d report=%d", rec.probeCalls, rec.applyCalls, api.reportCalls)
	}
	if summary.ClientUpdate == nil || summary.ClientUpdate.Status != "ok" {
		t.Fatalf("client update = %+v", summary.ClientUpdate)
	}
}

func TestRunPassesStateIDAndGuardToStatefulUpdater(t *testing.T) {
	restart := &fakeRestart{}
	updater := &statefulUpdater{fakeUpdater: fakeUpdater{restart: restart}}
	api := &fakeAPI{syncResp: protocol.SyncResponse{
		APIVersion: 1, StateID: "st_42",
		Tools:        []protocol.ToolTarget{releaseTarget("codex", "1.0.0")},
		ClientUpdate: &protocol.ClientUpdate{Version: "0.9.0", Artifact: protocol.Artifact{URL: "http://x/ces", SHA256: strings.Repeat("b", 64)}},
	}}
	rec := &fakeReconciler{}
	agent, guard, _, _ := newTestAgent(t, api, rec)
	agent.Updater = updater
	if _, err := agent.Run(context.Background(), Options{}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if updater.calls != 1 || restart.calls != 1 {
		t.Fatalf("updater calls=%d restart calls=%d", updater.calls, restart.calls)
	}
	if updater.stateID != "st_42" {
		t.Fatalf("stateID = %q, want st_42", updater.stateID)
	}
	if updater.guard != guard {
		t.Fatalf("guard = %v, want active sync guard", updater.guard)
	}
}

func TestRunClientUpdateLoopMarkerContinuesOnce(t *testing.T) {
	api := &fakeAPI{syncResp: protocol.SyncResponse{
		APIVersion: 1, StateID: "st_1",
		Tools:        []protocol.ToolTarget{releaseTarget("codex", "1.0.0")},
		ClientUpdate: &protocol.ClientUpdate{Version: "0.9.0", Artifact: protocol.Artifact{URL: "http://x/ces", SHA256: strings.Repeat("b", 64)}},
	}}
	rec := &fakeReconciler{}
	agent, _, _, _ := newTestAgent(t, api, rec)
	updater := &fakeUpdater{err: selfupdate.ErrUpdateLoop}
	agent.Updater = updater
	agent.LookupEnv = func(key string) (string, bool) {
		if key == selfupdate.MarkerEnvKey {
			return selfupdate.Marker("st_1", "0.9.0"), true
		}
		return "", false
	}
	summary, err := agent.Run(context.Background(), Options{})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if updater.calls != 0 {
		t.Fatalf("updater called %d times despite marker", updater.calls)
	}
	if rec.applyCalls != 1 {
		t.Fatalf("applyCalls = %d, want 1", rec.applyCalls)
	}
	if api.reportCalls != 1 || len(api.reportReq.Results) != 2 {
		t.Fatalf("report = %+v", api.reportReq)
	}
	if api.reportReq.Results[0].Surface != "client" || api.reportReq.Results[0].Status != "ok" {
		t.Fatalf("client report = %+v", api.reportReq.Results[0])
	}
	if summary.ClientUpdate == nil || summary.ClientUpdate.Action != "updated" {
		t.Fatalf("client update = %+v", summary.ClientUpdate)
	}
}

func TestRunClientUpdateErrUpdateLoopContinues(t *testing.T) {
	api := &fakeAPI{syncResp: protocol.SyncResponse{
		APIVersion: 1, StateID: "st_1",
		Tools:        []protocol.ToolTarget{releaseTarget("codex", "1.0.0")},
		ClientUpdate: &protocol.ClientUpdate{Version: "0.9.0", Artifact: protocol.Artifact{URL: "http://x/ces", SHA256: strings.Repeat("b", 64)}},
	}}
	rec := &fakeReconciler{}
	agent, _, _, _ := newTestAgent(t, api, rec)
	agent.Updater = &fakeUpdater{err: selfupdate.ErrUpdateLoop}
	if _, err := agent.Run(context.Background(), Options{}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if rec.applyCalls != 1 {
		t.Fatalf("applyCalls = %d, want 1", rec.applyCalls)
	}
}

func TestRunClientUpdateFailureReportsAndStops(t *testing.T) {
	api := &fakeAPI{syncResp: protocol.SyncResponse{
		APIVersion: 1, StateID: "st_1",
		Tools:        []protocol.ToolTarget{releaseTarget("codex", "1.0.0")},
		ClientUpdate: &protocol.ClientUpdate{Version: "0.9.0", Artifact: protocol.Artifact{URL: "http://x/ces", SHA256: strings.Repeat("b", 64)}},
	}}
	rec := &fakeReconciler{}
	agent, _, _, _ := newTestAgent(t, api, rec)
	agent.Updater = &fakeUpdater{err: fmt.Errorf("checksum mismatch")}
	summary, err := agent.Run(context.Background(), Options{})
	if err == nil {
		t.Fatal("Run() = nil error, want failure")
	}
	if rec.applyCalls != 0 {
		t.Fatalf("applyCalls = %d, want 0", rec.applyCalls)
	}
	if api.reportCalls != 1 || len(api.reportReq.Results) != 1 {
		t.Fatalf("report = %+v", api.reportReq)
	}
	if api.reportReq.Results[0].Surface != "client" || api.reportReq.Results[0].Status != "failed" {
		t.Fatalf("client result = %+v", api.reportReq.Results[0])
	}
	if summary.ClientUpdate == nil || summary.ClientUpdate.Status != "failed" {
		t.Fatalf("client update = %+v", summary.ClientUpdate)
	}
}
