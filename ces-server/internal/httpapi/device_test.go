package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/yujinping/ces/ces-server/internal/store"
	"github.com/yujinping/ces/internal/protocol"
)

func decodeSync(t *testing.T, body []byte) protocol.SyncResponse {
	t.Helper()
	var resp protocol.SyncResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode sync response %q: %v", string(body), err)
	}
	return resp
}

func TestSyncRejectsMissingAndRevokedToken(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(http.MethodPost, "/api/v1/sync", syncBody("i1", "mbp", "darwin", "arm64", "0.8.0"), nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token status = %d, want 401", rec.Code)
	}
	rec = env.do(http.MethodPost, "/api/v1/sync", syncBody("i1", "mbp", "darwin", "arm64", "0.8.0"), bearer("ces_dev_unknown"))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unknown token status = %d, want 401", rec.Code)
	}
	id, plain := env.createDeviceToken("mbp", "")
	if err := env.store.RevokeDeviceToken(context.Background(), id, "test"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	rec = env.do(http.MethodPost, "/api/v1/sync", syncBody("i1", "mbp", "darwin", "arm64", "0.8.0"), bearer(plain))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token status = %d, want 401", rec.Code)
	}
}

func TestSyncBindsMachineAndBuildsTargets(t *testing.T) {
	env := newTestEnv(t)
	env.seedTool("codex", store.ToolTargets{Mode: "all"}, []store.AssetInput{
		releaseAsset("darwin", "arm64", "codex-aarch64-apple-darwin.tar.gz"),
		releaseAsset("linux", "amd64", "codex-x86_64-linux.tar.gz"),
	}, "0.177.4")
	_, plain := env.createDeviceToken("mbp", "office")

	rec := env.do(http.MethodPost, "/api/v1/sync", syncBody("install-1", "mbp", "darwin", "arm64", "0.8.0"), bearer(plain))
	if rec.Code != http.StatusOK {
		t.Fatalf("sync status = %d body=%s", rec.Code, rec.Body.String())
	}
	resp := decodeSync(t, rec.Body.Bytes())
	if resp.APIVersion != protocol.APIVersion || resp.StateID == "" {
		t.Fatalf("sync response = %+v", resp)
	}
	if len(resp.Tools) != 1 {
		t.Fatalf("tools len = %d, want 1", len(resp.Tools))
	}
	target := resp.Tools[0]
	if target.ID != "codex" || target.Version != "0.177.4" || target.Kind != "tool" || target.Blocked != "" {
		t.Fatalf("target = %+v", target)
	}
	if target.Install.Release == nil {
		t.Fatalf("missing release install: %+v", target.Install)
	}
	if target.Install.Release.Command != "codex" || target.Install.Release.Dir != "/usr/local/bin" {
		t.Fatalf("release install = %+v", target.Install.Release)
	}
	if target.Install.Release.Artifact.SHA256 != testSHA {
		t.Fatalf("artifact sha = %q", target.Install.Release.Artifact.SHA256)
	}
	if target.Install.Release.Artifact.URL == "" {
		t.Fatalf("artifact url empty")
	}

	machines, err := env.store.ListMachines(context.Background())
	if err != nil {
		t.Fatalf("list machines: %v", err)
	}
	if len(machines) != 1 || machines[0].Name != "mbp" || machines[0].Group != "office" {
		t.Fatalf("machines = %+v", machines)
	}
	tokens, err := env.store.ListDeviceTokens(context.Background())
	if err != nil {
		t.Fatalf("list tokens: %v", err)
	}
	if tokens[0].MachineID == nil || *tokens[0].MachineID != machines[0].ID {
		t.Fatalf("token not bound: %+v", tokens[0])
	}

	// Same install_id reusing the token updates the machine, does not duplicate.
	rec = env.do(http.MethodPost, "/api/v1/sync", syncBody("install-1", "mbp-renamed", "darwin", "arm64", "0.8.1"), bearer(plain))
	if rec.Code != http.StatusOK {
		t.Fatalf("second sync status = %d body=%s", rec.Code, rec.Body.String())
	}
	machines, _ = env.store.ListMachines(context.Background())
	if len(machines) != 1 || machines[0].Name != "mbp-renamed" {
		t.Fatalf("machines after rename = %+v", machines)
	}
}

func TestSyncInstallIDChangeReturnsConflict(t *testing.T) {
	env := newTestEnv(t)
	_, plain := env.createDeviceToken("mbp", "")
	rec := env.do(http.MethodPost, "/api/v1/sync", syncBody("install-1", "mbp", "darwin", "arm64", "0.8.0"), bearer(plain))
	if rec.Code != http.StatusOK {
		t.Fatalf("first sync status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.do(http.MethodPost, "/api/v1/sync", syncBody("install-2", "mbp", "darwin", "arm64", "0.8.0"), bearer(plain))
	if rec.Code != http.StatusConflict {
		t.Fatalf("install_id change status = %d, want 409 body=%s", rec.Code, rec.Body.String())
	}
}

func TestSyncDryRunDoesNotRegisterMachineOrState(t *testing.T) {
	env := newTestEnv(t)
	env.seedTool("codex", store.ToolTargets{Mode: "all"}, []store.AssetInput{
		releaseAsset("darwin", "arm64", "codex.tar.gz"),
	}, "0.177.4")
	_, plain := env.createDeviceToken("mbp", "")

	body := syncBody("install-1", "mbp", "darwin", "arm64", "0.8.0")
	body["dry_run"] = true
	rec := env.do(http.MethodPost, "/api/v1/sync", body, bearer(plain))
	if rec.Code != http.StatusOK {
		t.Fatalf("dry-run status = %d body=%s", rec.Code, rec.Body.String())
	}
	resp := decodeSync(t, rec.Body.Bytes())
	if resp.StateID != "" {
		t.Fatalf("dry-run state_id = %q, want empty", resp.StateID)
	}
	if len(resp.Tools) != 1 {
		t.Fatalf("dry-run tools = %d, want 1", len(resp.Tools))
	}
	count, err := env.store.CountMachines(context.Background())
	if err != nil {
		t.Fatalf("count machines: %v", err)
	}
	if count != 0 {
		t.Fatalf("dry-run registered %d machines", count)
	}
	runs, err := env.store.ListSyncRuns(context.Background(), 10)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(runs) != 0 {
		t.Fatalf("dry-run created %d runs", len(runs))
	}
}

func TestSyncBlockedWhenPlatformAssetMissing(t *testing.T) {
	env := newTestEnv(t)
	env.seedTool("linux-tool", store.ToolTargets{Mode: "all"}, []store.AssetInput{
		releaseAsset("linux", "amd64", "linux-tool.tar.gz"),
	}, "1.2.3")
	_, plain := env.createDeviceToken("mbp", "")
	rec := env.do(http.MethodPost, "/api/v1/sync", syncBody("install-1", "mbp", "darwin", "arm64", "0.8.0"), bearer(plain))
	if rec.Code != http.StatusOK {
		t.Fatalf("sync status = %d body=%s", rec.Code, rec.Body.String())
	}
	resp := decodeSync(t, rec.Body.Bytes())
	if len(resp.Tools) != 1 {
		t.Fatalf("tools = %+v", resp.Tools)
	}
	if resp.Tools[0].Blocked == "" {
		t.Fatalf("expected blocked target for missing asset: %+v", resp.Tools[0])
	}
	if resp.Tools[0].Version != "1.2.3" {
		t.Fatalf("blocked target version = %q", resp.Tools[0].Version)
	}
}

func TestSyncSkipsDisabledAndUntargetedTools(t *testing.T) {
	env := newTestEnv(t)
	asset := []store.AssetInput{releaseAsset("darwin", "arm64", "tool.tar.gz")}
	env.seedTool("included", store.ToolTargets{Mode: "all"}, asset, "1.0.0")
	disabled := env.seedTool("disabled", store.ToolTargets{Mode: "all"}, asset, "1.0.0")
	env.seedTool("other", store.ToolTargets{Mode: "machines", MachineIDs: []string{"other-machine"}}, asset, "1.0.0")
	f := false
	if _, err := env.store.UpdateToolFields(context.Background(), disabled.ID, store.ToolFieldsPatch{Enabled: &f}, "test"); err != nil {
		t.Fatalf("disable tool: %v", err)
	}
	_, plain := env.createDeviceToken("mbp", "")
	rec := env.do(http.MethodPost, "/api/v1/sync", syncBody("install-1", "mbp", "darwin", "arm64", "0.8.0"), bearer(plain))
	if rec.Code != http.StatusOK {
		t.Fatalf("sync status = %d body=%s", rec.Code, rec.Body.String())
	}
	resp := decodeSync(t, rec.Body.Bytes())
	if len(resp.Tools) != 1 || resp.Tools[0].ID != "included" {
		t.Fatalf("tools = %+v", resp.Tools)
	}
}

func TestSyncIncludesClientUpdateWhenOutdated(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	clientTool, err := env.store.GetTool(ctx, "client:ces")
	if err != nil {
		t.Fatalf("get client tool: %v", err)
	}
	version, _, err := env.store.UpsertToolVersion(ctx, clientTool.ID, store.ToolVersionInput{
		Version: "0.9.0", UpstreamTag: "v0.9.0",
		Assets: []store.AssetInput{releaseAsset("darwin", "arm64", "ces-aarch64-apple-darwin.tar.gz")},
	}, "test")
	if err != nil {
		t.Fatalf("upsert client version: %v", err)
	}
	if _, err := env.store.ApplyAutoPromotion(ctx, clientTool.ID, version.ID, "test"); err != nil {
		t.Fatalf("set client desired: %v", err)
	}
	_, plain := env.createDeviceToken("mbp", "")

	rec := env.do(http.MethodPost, "/api/v1/sync", syncBody("install-1", "mbp", "darwin", "arm64", "0.8.0"), bearer(plain))
	if rec.Code != http.StatusOK {
		t.Fatalf("sync status = %d body=%s", rec.Code, rec.Body.String())
	}
	resp := decodeSync(t, rec.Body.Bytes())
	if resp.ClientUpdate == nil {
		t.Fatal("expected client_update")
	}
	if resp.ClientUpdate.Version != "0.9.0" || resp.ClientUpdate.Artifact.SHA256 != testSHA {
		t.Fatalf("client_update = %+v", resp.ClientUpdate)
	}

	// A machine already running the desired version gets no update.
	_, plain2 := env.createDeviceToken("mbp2", "")
	rec = env.do(http.MethodPost, "/api/v1/sync", syncBody("install-2", "mbp2", "darwin", "arm64", "0.9.0"), bearer(plain2))
	if rec.Code != http.StatusOK {
		t.Fatalf("sync status = %d body=%s", rec.Code, rec.Body.String())
	}
	resp = decodeSync(t, rec.Body.Bytes())
	if resp.ClientUpdate != nil {
		t.Fatalf("up-to-date client still got update: %+v", resp.ClientUpdate)
	}
}

func TestSyncClientUpdateOmittedWhenBlocked(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	clientTool, _ := env.store.GetTool(ctx, "client:ces")
	version, _, err := env.store.UpsertToolVersion(ctx, clientTool.ID, store.ToolVersionInput{
		Version: "0.9.0",
		Assets:  []store.AssetInput{releaseAsset("linux", "amd64", "ces-linux.tar.gz")},
	}, "test")
	if err != nil {
		t.Fatalf("upsert client version: %v", err)
	}
	if _, err := env.store.ApplyAutoPromotion(ctx, clientTool.ID, version.ID, "test"); err != nil {
		t.Fatalf("promote client: %v", err)
	}
	_, plain := env.createDeviceToken("mbp", "")
	rec := env.do(http.MethodPost, "/api/v1/sync", syncBody("install-1", "mbp", "darwin", "arm64", "0.8.0"), bearer(plain))
	if rec.Code != http.StatusOK {
		t.Fatalf("sync status = %d body=%s", rec.Code, rec.Body.String())
	}
	resp := decodeSync(t, rec.Body.Bytes())
	if resp.ClientUpdate != nil {
		t.Fatalf("blocked client update must be omitted: %+v", resp.ClientUpdate)
	}
}

func TestReportOwnershipIdempotencyAndInventory(t *testing.T) {
	env := newTestEnv(t)
	env.seedTool("codex", store.ToolTargets{Mode: "all"}, []store.AssetInput{
		releaseAsset("darwin", "arm64", "codex.tar.gz"),
	}, "0.177.4")
	_, plainA := env.createDeviceToken("a", "")
	_, plainB := env.createDeviceToken("b", "")

	rec := env.do(http.MethodPost, "/api/v1/sync", syncBody("install-a", "a", "darwin", "arm64", "0.8.0"), bearer(plainA))
	if rec.Code != http.StatusOK {
		t.Fatalf("sync a status = %d body=%s", rec.Code, rec.Body.String())
	}
	stateA := decodeSync(t, rec.Body.Bytes()).StateID
	rec = env.do(http.MethodPost, "/api/v1/sync", syncBody("install-b", "b", "darwin", "arm64", "0.8.0"), bearer(plainB))
	if rec.Code != http.StatusOK {
		t.Fatalf("sync b status = %d body=%s", rec.Code, rec.Body.String())
	}
	stateB := decodeSync(t, rec.Body.Bytes()).StateID

	okReport := map[string]any{
		"api_version": protocol.APIVersion,
		"state_id":    stateA,
		"results": []map[string]any{{
			"surface": "tool", "kind": "tool", "id": "codex", "action": "upgraded",
			"from": "0.1.0", "to": "0.177.4", "status": "ok",
		}},
	}
	// Token B cannot report against machine A's state.
	rec = env.do(http.MethodPost, "/api/v1/sync/report", okReport, bearer(plainB))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-machine report status = %d, want 403 body=%s", rec.Code, rec.Body.String())
	}
	// Unknown state → 404.
	unknown := map[string]any{"api_version": protocol.APIVersion, "state_id": "st_missing", "results": okReport["results"]}
	rec = env.do(http.MethodPost, "/api/v1/sync/report", unknown, bearer(plainA))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown state report status = %d, want 404", rec.Code)
	}
	// Missing state_id → 400.
	invalid := map[string]any{"api_version": protocol.APIVersion, "results": okReport["results"]}
	rec = env.do(http.MethodPost, "/api/v1/sync/report", invalid, bearer(plainA))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing state_id status = %d, want 400", rec.Code)
	}

	rec = env.do(http.MethodPost, "/api/v1/sync/report", okReport, bearer(plainA))
	if rec.Code != http.StatusOK {
		t.Fatalf("report status = %d body=%s", rec.Code, rec.Body.String())
	}
	first := decodeMap(t, rec)
	if first["current"] != true || first["status"] != "ok" || first["state_id"] != stateA {
		t.Fatalf("report response = %v", first)
	}
	// Exactly the same report again is idempotent.
	rec = env.do(http.MethodPost, "/api/v1/sync/report", okReport, bearer(plainA))
	if rec.Code != http.StatusOK {
		t.Fatalf("repeat report status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := decodeMap(t, rec); got["current"] != true || got["status"] != "ok" {
		t.Fatalf("repeat report response = %v", got)
	}
	results, err := env.store.ListResultsForState(context.Background(), stateA)
	if err != nil {
		t.Fatalf("list results: %v", err)
	}
	if len(results) != 1 || results[0].ID != "codex" || results[0].To != "0.177.4" {
		t.Fatalf("results = %+v", results)
	}
	machines, _ := env.store.ListMachines(context.Background())
	var machineA store.Machine
	for _, m := range machines {
		if m.Name == "a" {
			machineA = m
		}
	}
	inv, err := env.store.ListInventory(context.Background(), machineA.ID)
	if err != nil {
		t.Fatalf("list inventory: %v", err)
	}
	if len(inv) != 1 || inv[0].ID != "codex" || inv[0].Version != "0.177.4" {
		t.Fatalf("inventory after report = %+v", inv)
	}
	_ = stateB
}

func TestReportPartialUpdatesRunStatus(t *testing.T) {
	env := newTestEnv(t)
	env.seedTool("codex", store.ToolTargets{Mode: "all"}, []store.AssetInput{
		releaseAsset("darwin", "arm64", "codex.tar.gz"),
	}, "0.177.4")
	env.seedTool("jq", store.ToolTargets{Mode: "all"}, []store.AssetInput{
		releaseAsset("darwin", "arm64", "jq.tar.gz"),
	}, "1.7.1")
	_, plain := env.createDeviceToken("mbp", "")
	rec := env.do(http.MethodPost, "/api/v1/sync", syncBody("install-1", "mbp", "darwin", "arm64", "0.8.0"), bearer(plain))
	if rec.Code != http.StatusOK {
		t.Fatalf("sync status = %d body=%s", rec.Code, rec.Body.String())
	}
	stateID := decodeSync(t, rec.Body.Bytes()).StateID

	report := map[string]any{
		"api_version": protocol.APIVersion,
		"state_id":    stateID,
		"results": []map[string]any{
			{"surface": "tool", "kind": "tool", "id": "codex", "action": "upgraded", "to": "0.177.4", "status": "ok"},
			{"surface": "tool", "kind": "tool", "id": "jq", "action": "install", "to": "1.7.1", "status": "failed", "reason": "sha256 mismatch"},
		},
	}
	rec = env.do(http.MethodPost, "/api/v1/sync/report", report, bearer(plain))
	if rec.Code != http.StatusOK {
		t.Fatalf("partial report status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := decodeMap(t, rec); got["status"] != "partial" || got["current"] != true {
		t.Fatalf("partial report response = %v", got)
	}
}

func TestReportOnOldStateDoesNotOverwriteCurrent(t *testing.T) {
	env := newTestEnv(t)
	env.seedTool("codex", store.ToolTargets{Mode: "all"}, []store.AssetInput{
		releaseAsset("darwin", "arm64", "codex.tar.gz"),
	}, "0.177.4")
	_, plain := env.createDeviceToken("mbp", "")
	rec := env.do(http.MethodPost, "/api/v1/sync", syncBody("install-1", "mbp", "darwin", "arm64", "0.8.0"), bearer(plain))
	oldState := decodeSync(t, rec.Body.Bytes()).StateID
	rec = env.do(http.MethodPost, "/api/v1/sync", syncBody("install-1", "mbp", "darwin", "arm64", "0.8.0"), bearer(plain))
	newState := decodeSync(t, rec.Body.Bytes()).StateID
	if oldState == newState {
		t.Fatal("expected distinct state ids")
	}
	report := map[string]any{
		"api_version": protocol.APIVersion,
		"state_id":    oldState,
		"results": []map[string]any{
			{"surface": "tool", "kind": "tool", "id": "codex", "action": "install", "to": "0.177.4", "status": "failed", "reason": "boom"},
		},
	}
	rec = env.do(http.MethodPost, "/api/v1/sync/report", report, bearer(plain))
	if rec.Code != http.StatusOK {
		t.Fatalf("old state report status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := decodeMap(t, rec); got["current"] != false {
		t.Fatalf("old state report response = %v", got)
	}
	machines, _ := env.store.ListMachines(context.Background())
	run, found, err := env.store.LatestSyncRun(context.Background(), machines[0].ID)
	if err != nil || !found {
		t.Fatalf("latest run: %v found=%v", err, found)
	}
	if run.Status != "pending" {
		t.Fatalf("latest run status changed to %q by old report", run.Status)
	}
}
