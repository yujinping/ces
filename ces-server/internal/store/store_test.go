package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yujinping/ces/ces-server/internal/auth"
	"github.com/yujinping/ces/ces-server/internal/catalog"
	"github.com/yujinping/ces/internal/protocol"
)

const testSHA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func openTestStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "ces.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestOpenAppliesMigrationAndPragmas(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	version, err := s.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("schema version: %v", err)
	}
	if version != 2 {
		t.Fatalf("schema version = %d, want 2", version)
	}
	var mode string
	if err := s.db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatalf("journal mode: %v", err)
	}
	if !strings.EqualFold(mode, "wal") {
		t.Fatalf("journal_mode = %q, want wal", mode)
	}
	var fk int
	if err := s.db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil {
		t.Fatalf("foreign_keys: %v", err)
	}
	if fk != 1 {
		t.Fatalf("foreign_keys = %d, want 1", fk)
	}
	// Re-opening an already migrated database must be a no-op.
	s2, err := Open(ctx, filepath.Join(t.TempDir(), "ces.db"))
	if err == nil {
		_ = s2.Close()
	}
	again, err := Open(ctx, s.dbPathForTest(t))
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer again.Close()
	if v, _ := again.SchemaVersion(ctx); v != 2 {
		t.Fatalf("reopened schema version = %d", v)
	}
}

func (s *Store) dbPathForTest(t *testing.T) string {
	t.Helper()
	var path string
	if err := s.db.QueryRowContext(context.Background(), `PRAGMA database_list`).Scan(new(int), new(string), &path); err != nil {
		t.Fatalf("database_list: %v", err)
	}
	return path
}

func TestForeignKeyEnforced(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	_, err := s.db.ExecContext(ctx, `INSERT INTO tool_targets (tool_id, target_type, target_id) VALUES ('missing', 'machine', 'm1')`)
	if err == nil {
		t.Fatal("expected foreign key violation")
	}
}

func TestDeviceTokenStoresOnlyHash(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	plain, hash, prefix := auth.NewDeviceToken()
	tok, err := s.CreateDeviceToken(ctx, DeviceTokenInput{ID: "tok_1", Hash: hash, Prefix: prefix, Name: "mbp"}, "admin")
	if err != nil {
		t.Fatalf("create token: %v", err)
	}
	if tok.TokenHash != hash {
		t.Fatalf("token hash mismatch")
	}
	var stored string
	if err := s.db.QueryRowContext(ctx, `SELECT token_hash FROM device_tokens WHERE id = ?`, tok.ID).Scan(&stored); err != nil {
		t.Fatalf("query token: %v", err)
	}
	if stored == plain || strings.Contains(stored, plain) {
		t.Fatal("plaintext token must never be stored")
	}
	found, err := s.AuthenticateDeviceToken(ctx, auth.HashToken(plain))
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	if found.ID != "tok_1" {
		t.Fatalf("authenticated wrong token: %s", found.ID)
	}
	if err := s.RevokeDeviceToken(ctx, tok.ID, "admin"); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := s.AuthenticateDeviceToken(ctx, auth.HashToken(plain)); err != ErrTokenRevoked {
		t.Fatalf("revoked token auth err = %v, want ErrTokenRevoked", err)
	}
}

func TestResolveMachineForSyncBindsOnceAndEnforcesInstallID(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	plain, hash, prefix := auth.NewDeviceToken()
	if _, err := s.CreateDeviceToken(ctx, DeviceTokenInput{ID: "tok_1", Hash: hash, Prefix: prefix, Name: "hinted"}, "admin"); err != nil {
		t.Fatalf("create token: %v", err)
	}
	tok, err := s.AuthenticateDeviceToken(ctx, auth.HashToken(plain))
	if err != nil {
		t.Fatalf("auth: %v", err)
	}
	info := protocol.MachineInfo{InstallID: "install-1", Name: "mbp", Hostname: "mbp.local", OS: "darwin", Arch: "arm64", ClientVersion: "0.8.0"}
	m1, err := s.ResolveMachineForSync(ctx, tok.ID, info)
	if err != nil {
		t.Fatalf("first bind: %v", err)
	}
	if m1.InstallID != "install-1" || m1.Name != "mbp" {
		t.Fatalf("unexpected machine: %+v", m1)
	}
	m2, err := s.ResolveMachineForSync(ctx, tok.ID, info)
	if err != nil || m2.ID != m1.ID {
		t.Fatalf("second sync should reuse machine: %v %+v", err, m2)
	}
	other := info
	other.InstallID = "install-2"
	if _, err := s.ResolveMachineForSync(ctx, tok.ID, other); err != ErrInstallIDConflict {
		t.Fatalf("install_id change err = %v, want ErrInstallIDConflict", err)
	}
}

func TestCreateToolAndDeleteCascade(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	tool, err := s.CreateTool(ctx, CreateToolInput{
		Name: "codex", Driver: "release",
		Source:  catalog.Source{Type: "github_release", Repo: "openai/codex", URL: "https://github.com/openai/codex"},
		Install: catalog.InstallDesc{Driver: "release", Command: "codex", Dir: "/usr/local/bin"},
		Track:   "latest", Channel: "stable", Enabled: true,
		Targets:    ToolTargets{Mode: "all"},
		Version:    ToolVersionInput{Version: "0.177.4", Status: "ready", Assets: []AssetInput{{OS: "darwin", Arch: "arm64", URL: "https://example.com/codex.tar.gz", SHA256: testSHA, Format: "tar.gz"}}},
		SetDesired: true,
	}, "admin")
	if err != nil {
		t.Fatalf("create tool: %v", err)
	}
	if tool.DesiredVersion != "0.177.4" || tool.LatestVersion != "0.177.4" {
		t.Fatalf("unexpected tool versions: %+v", tool)
	}
	if _, err := s.CreateTool(ctx, CreateToolInput{Name: "codex", Driver: "release", Install: catalog.InstallDesc{Driver: "release"}, Enabled: true}, "admin"); err != ErrConflict && (err == nil || !strings.Contains(err.Error(), "conflict")) {
		t.Fatalf("duplicate tool err = %v", err)
	}
	versions, err := s.ListToolVersions(ctx, tool.ID)
	if err != nil || len(versions) != 1 || len(versions[0].Assets) != 1 {
		t.Fatalf("versions: %v %+v", err, versions)
	}
	if err := s.DeleteTool(ctx, tool.ID, "admin"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := s.GetTool(ctx, tool.ID); err != ErrNotFound {
		t.Fatalf("deleted tool lookup err = %v", err)
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tool_versions WHERE tool_id = ?`, tool.ID).Scan(&count); err != nil {
		t.Fatalf("count versions: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected cascade delete of versions, got %d", count)
	}
}

func TestToolVersionCandidatesPersistAndUpdate(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	selected := AssetInput{OS: "darwin", Arch: "arm64", URL: "https://example.com/codex.tar.gz", Filename: "codex-aarch64-apple-darwin.tar.gz", SHA256: testSHA, Format: "tar.gz"}
	alternate := AssetInput{OS: "darwin", Arch: "arm64", URL: "https://example.com/codex-app-server.tar.gz", Filename: "codex-app-server-aarch64-apple-darwin.tar.gz", SHA256: testSHA, Format: "tar.gz", NeedsChoice: true}
	tool, err := s.CreateTool(ctx, CreateToolInput{
		Name: "codex", Driver: "release",
		Source:  catalog.Source{Type: "github_release", Repo: "openai/codex"},
		Install: catalog.InstallDesc{Driver: "release", Command: "codex", Dir: "/usr/local/bin"},
		Track:   catalog.TrackLatest, Channel: catalog.ChannelStable, Enabled: true, Targets: ToolTargets{Mode: "all"},
		Version:    ToolVersionInput{Version: "0.177.4", Status: "ready", Assets: []AssetInput{selected}, Candidates: []AssetInput{selected, alternate}},
		SetDesired: true,
	}, "admin")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	v, err := s.GetToolVersionByNumber(ctx, tool.ID, "0.177.4")
	if err != nil {
		t.Fatalf("get version: %v", err)
	}
	if len(v.Candidates) != 2 || v.Candidates[1].Filename != alternate.Filename || !v.Candidates[1].NeedsChoice {
		t.Fatalf("candidates = %+v", v.Candidates)
	}

	updatedCandidate := alternate
	updatedCandidate.URL = "https://example.com/codex-app-server-new.tar.gz"
	if _, _, err := s.UpsertToolVersion(ctx, tool.ID, ToolVersionInput{
		Version: "0.177.4", Status: "ready", Assets: []AssetInput{selected}, Candidates: []AssetInput{updatedCandidate},
	}, "admin"); err != nil {
		t.Fatalf("update candidates: %v", err)
	}
	v, _ = s.GetToolVersionByNumber(ctx, tool.ID, "0.177.4")
	if len(v.Candidates) != 1 || v.Candidates[0].URL != updatedCandidate.URL || !v.Candidates[0].NeedsChoice {
		t.Fatalf("updated candidates = %+v", v.Candidates)
	}
	if _, _, err := s.UpsertToolVersion(ctx, tool.ID, ToolVersionInput{Version: "0.177.4", Status: "ready", Assets: []AssetInput{selected}}, "admin"); err != nil {
		t.Fatalf("update without candidates: %v", err)
	}
	v, _ = s.GetToolVersionByNumber(ctx, tool.ID, "0.177.4")
	if len(v.Candidates) != 1 || v.Candidates[0].URL != updatedCandidate.URL || !v.Candidates[0].NeedsChoice {
		t.Fatalf("nil candidates should preserve stored candidates: %+v", v.Candidates)
	}
}

func TestChoosePlatformAssetUpdatesOnePlatformAndPreference(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	darwinMain := AssetInput{OS: "darwin", Arch: "arm64", URL: "https://example.com/codex-darwin.tar.gz", Filename: "codex-aarch64-apple-darwin.tar.gz", SHA256: testSHA, Format: "tar.gz", NeedsChoice: true}
	darwinAlt := AssetInput{OS: "darwin", Arch: "arm64", URL: "https://example.com/codex-app-server-darwin.tar.gz", Filename: "codex-app-server-aarch64-apple-darwin.tar.gz", SHA256: testSHA, Format: "tar.gz", NeedsChoice: true}
	linuxMain := AssetInput{OS: "linux", Arch: "amd64", URL: "https://example.com/codex-linux.tar.gz", Filename: "codex-x86_64-unknown-linux-musl.tar.gz", SHA256: testSHA, Format: "tar.gz", NeedsChoice: true}
	linuxAlt := AssetInput{OS: "linux", Arch: "amd64", URL: "https://example.com/codex-app-server-linux.tar.gz", Filename: "codex-app-server-x86_64-unknown-linux-musl.tar.gz", SHA256: testSHA, Format: "tar.gz", NeedsChoice: true}
	tool, err := s.CreateTool(ctx, CreateToolInput{
		Name: "codex", Driver: "release",
		Source:  catalog.Source{Type: "github_release", Repo: "openai/codex"},
		Install: catalog.InstallDesc{Driver: "release", Command: "codex", Dir: "/usr/local/bin"},
		Track:   catalog.TrackLatest, Channel: catalog.ChannelStable, Enabled: true, Targets: ToolTargets{Mode: "all"},
		Version: ToolVersionInput{
			Version: "0.177.4", Status: "ready",
			Assets:     []AssetInput{darwinMain, linuxMain},
			Candidates: []AssetInput{darwinMain, darwinAlt, linuxMain, linuxAlt},
		},
		SetDesired: true,
	}, "admin")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	updated, err := s.ChoosePlatformAsset(ctx, tool.ID, AssetChoice{Platform: "darwin/arm64", URL: darwinAlt.URL}, "admin")
	if err != nil {
		t.Fatalf("choose asset: %v", err)
	}
	if got := updated.Install.AssetPreferences["darwin/arm64"]; got != "codex-app-server-$TRIPLE.tar.gz" {
		t.Fatalf("asset preference = %q", got)
	}
	if _, exists := updated.Install.AssetPreferences["linux/amd64"]; exists {
		t.Fatalf("other platform preference changed: %+v", updated.Install.AssetPreferences)
	}
	v, _ := s.GetToolVersionByNumber(ctx, tool.ID, "0.177.4")
	byPlatform := map[string]Asset{}
	for _, asset := range v.Assets {
		byPlatform[asset.OS+"/"+asset.Arch] = asset
	}
	if byPlatform["darwin/arm64"].URL != darwinAlt.URL || byPlatform["linux/amd64"].URL != linuxMain.URL {
		t.Fatalf("assets after choice = %+v", byPlatform)
	}
	for _, candidate := range v.Candidates {
		platform := candidate.OS + "/" + candidate.Arch
		if platform == "darwin/arm64" && candidate.NeedsChoice {
			t.Fatalf("confirmed platform still needs choice: %+v", candidate)
		}
		if platform == "linux/amd64" && !candidate.NeedsChoice {
			t.Fatalf("other platform should keep needs_choice: %+v", candidate)
		}
	}
	events, _ := s.ListAudit(ctx, 20)
	foundAudit := false
	for _, event := range events {
		if event.Action == "tool.asset_choice" {
			foundAudit = true
			break
		}
	}
	if !foundAudit {
		t.Fatalf("missing tool.asset_choice audit: %+v", events)
	}
	if _, err := s.ChoosePlatformAsset(ctx, tool.ID, AssetChoice{Platform: "darwin/arm64", URL: "https://example.com/missing.tar.gz"}, "admin"); err == nil || !strings.Contains(err.Error(), "invalid input") {
		t.Fatalf("unknown candidate err = %v, want ErrInvalid", err)
	}
}

func TestCreateToolAuditWritten(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	tool, err := s.CreateTool(ctx, CreateToolInput{
		Name: "ripgrep", Driver: "npm",
		Install: catalog.InstallDesc{Driver: "npm", Package: "ripgrep", Command: "rg"},
		Enabled: true,
		Track:   "latest", Channel: "stable",
		Version:    ToolVersionInput{Version: "14.1.0", Status: "ready"},
		SetDesired: true,
	}, "admin")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	events, err := s.ListAudit(ctx, 10)
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if len(events) == 0 || events[0].EntityID != tool.ID || events[0].Action != "tool.create" {
		t.Fatalf("unexpected audit events: %+v", events)
	}
}

func setupMachineAndTool(t *testing.T, s *Store) (Machine, Tool) {
	t.Helper()
	ctx := context.Background()
	plain, hash, prefix := auth.NewDeviceToken()
	if _, err := s.CreateDeviceToken(ctx, DeviceTokenInput{ID: "tok_" + plain[len(plain)-6:], Hash: hash, Prefix: prefix}, "admin"); err != nil {
		t.Fatalf("create token: %v", err)
	}
	tok, err := s.AuthenticateDeviceToken(ctx, auth.HashToken(plain))
	if err != nil {
		t.Fatalf("auth: %v", err)
	}
	m, err := s.ResolveMachineForSync(ctx, tok.ID, protocol.MachineInfo{InstallID: "install-1", Name: "mbp", OS: "darwin", Arch: "arm64"})
	if err != nil {
		t.Fatalf("resolve machine: %v", err)
	}
	tool, err := s.CreateTool(ctx, CreateToolInput{
		Name: "codex", Driver: "release",
		Install: catalog.InstallDesc{Driver: "release", Command: "codex", Dir: "/usr/local/bin"},
		Track:   "latest", Channel: "stable", Enabled: true, Targets: ToolTargets{Mode: "all"},
		Version:    ToolVersionInput{Version: "0.177.4", Status: "ready", Assets: []AssetInput{{OS: "darwin", Arch: "arm64", URL: "https://example.com/codex.tar.gz", SHA256: testSHA}}},
		SetDesired: true,
	}, "admin")
	if err != nil {
		t.Fatalf("create tool: %v", err)
	}
	return m, tool
}

func TestDesiredStateAndReportIdempotency(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	m, _ := setupMachineAndTool(t, s)

	stateID := NewStateID()
	payload := []byte(`{"state_id":"` + stateID + `","tools":[]}`)
	if _, err := s.CreateDesiredState(ctx, stateID, m.ID, payload, []protocol.InventoryItem{{Kind: "tool", ID: "codex", Version: "0.177.0", Managed: true}}); err != nil {
		t.Fatalf("create state: %v", err)
	}
	results := []protocol.SyncResult{{Surface: "tool", Kind: "tool", ID: "codex", Action: "upgraded", Status: "ok", From: "0.177.0", To: "0.177.4"}}
	out, err := s.RecordReport(ctx, stateID, m.ID, results)
	if err != nil {
		t.Fatalf("first report: %v", err)
	}
	if !out.Current || out.RunStatus != "succeeded" || out.Accepted != 1 {
		t.Fatalf("unexpected outcome: %+v", out)
	}
	out2, err := s.RecordReport(ctx, stateID, m.ID, results)
	if err != nil || !out2.Current || out2.RunStatus != "succeeded" {
		t.Fatalf("second report: %v %+v", err, out2)
	}
	rows, err := s.ListResultsForState(ctx, stateID)
	if err != nil || len(rows) != 1 {
		t.Fatalf("expected exactly one idempotent result row, got %v %d", err, len(rows))
	}
	inv, err := s.ListInventory(ctx, m.ID)
	if err != nil || len(inv) != 1 || inv[0].Version != "0.177.4" {
		t.Fatalf("inventory after report: %v %+v", err, inv)
	}
	got, err := s.GetMachine(ctx, m.ID)
	if err != nil || got.LastSyncStatus != "succeeded" {
		t.Fatalf("machine status: %v %+v", err, got)
	}
}

func TestReportFromOtherMachineForbidden(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	m, _ := setupMachineAndTool(t, s)
	stateID := NewStateID()
	if _, err := s.CreateDesiredState(ctx, stateID, m.ID, []byte(`{}`), nil); err != nil {
		t.Fatalf("state: %v", err)
	}
	_, err := s.RecordReport(ctx, stateID, "m_other", []protocol.SyncResult{{Surface: "tool", Kind: "tool", ID: "codex", Action: "skip", Status: "ok"}})
	if err != ErrForbidden {
		t.Fatalf("err = %v, want ErrForbidden", err)
	}
}

func TestOldStateReportDoesNotOverwriteCurrentStatus(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	m, _ := setupMachineAndTool(t, s)
	oldID := NewStateID()
	if _, err := s.CreateDesiredState(ctx, oldID, m.ID, []byte(`{}`), nil); err != nil {
		t.Fatalf("old state: %v", err)
	}
	newID := NewStateID()
	if _, err := s.CreateDesiredState(ctx, newID, m.ID, []byte(`{}`), nil); err != nil {
		t.Fatalf("new state: %v", err)
	}
	if _, err := s.RecordReport(ctx, newID, m.ID, []protocol.SyncResult{{Surface: "tool", Kind: "tool", ID: "codex", Action: "skipped", Status: "ok"}}); err != nil {
		t.Fatalf("report new: %v", err)
	}
	out, err := s.RecordReport(ctx, oldID, m.ID, []protocol.SyncResult{{Surface: "tool", Kind: "tool", ID: "codex", Action: "upgraded", Status: "failed", Reason: "boom"}})
	if err != nil {
		t.Fatalf("report old: %v", err)
	}
	if out.Current {
		t.Fatal("old state report must not be current")
	}
	got, _ := s.GetMachine(ctx, m.ID)
	if got.LastSyncStatus != "succeeded" {
		t.Fatalf("old report overwrote machine status: %q", got.LastSyncStatus)
	}
}

func TestPromotionRespectsPinnedAndManualSetPins(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	_, tool := setupMachineAndTool(t, s)
	v2, _, err := s.UpsertToolVersion(ctx, tool.ID, ToolVersionInput{
		Version: "0.178.0", Status: "ready",
		Assets: []AssetInput{{OS: "darwin", Arch: "arm64", URL: "https://example.com/codex-0.178.0.tar.gz", SHA256: testSHA}},
	}, "scheduler")
	if err != nil {
		t.Fatalf("upsert version: %v", err)
	}
	changed, err := s.ApplyAutoPromotion(ctx, tool.ID, v2.ID, "scheduler")
	if err != nil || !changed {
		t.Fatalf("auto promote: changed=%v err=%v", changed, err)
	}
	updated, _ := s.GetTool(ctx, tool.ID)
	if updated.DesiredVersion != "0.178.0" {
		t.Fatalf("desired = %q", updated.DesiredVersion)
	}

	// Manual rollback to 0.177.4 forces pinned.
	old, err := s.GetToolVersionByNumber(ctx, tool.ID, "0.177.4")
	if err != nil {
		t.Fatalf("old version: %v", err)
	}
	rolled, err := s.SetDesiredVersionPinned(ctx, tool.ID, old.ID, "admin", "regression", true)
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if rolled.Track != "pinned" || rolled.DesiredVersion != "0.177.4" {
		t.Fatalf("unexpected rolled tool: %+v", rolled.Track)
	}
	changed, err = s.ApplyAutoPromotion(ctx, tool.ID, v2.ID, "scheduler")
	if err != nil || changed {
		t.Fatalf("pinned tool must not auto promote: changed=%v err=%v", changed, err)
	}
	events, _ := s.ListAudit(ctx, 20)
	if events[0].Action != "version.rollback" {
		t.Fatalf("latest audit = %q, want version.rollback", events[0].Action)
	}
}

func TestMarkTimedOutRuns(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	m, _ := setupMachineAndTool(t, s)
	stateID := NewStateID()
	if _, err := s.CreateDesiredState(ctx, stateID, m.ID, []byte(`{}`), nil); err != nil {
		t.Fatalf("state: %v", err)
	}
	n, err := s.MarkTimedOutRuns(ctx, "9999-01-01T00:00:00Z")
	if err != nil || n != 1 {
		t.Fatalf("timeout scan: n=%d err=%v", n, err)
	}
	run, ok, err := s.LatestSyncRun(ctx, m.ID)
	if err != nil || !ok || run.Status != "timeout" {
		t.Fatalf("run: %v %+v", err, run)
	}
	got, _ := s.GetMachine(ctx, m.ID)
	if got.LastSyncStatus != "timeout" {
		t.Fatalf("machine status = %q", got.LastSyncStatus)
	}
}
