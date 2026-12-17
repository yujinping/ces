package checker

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/yujinping/ces/ces-server/internal/auth"
	"github.com/yujinping/ces/ces-server/internal/catalog"
	"github.com/yujinping/ces/ces-server/internal/discover"
	"github.com/yujinping/ces/ces-server/internal/store"
	"github.com/yujinping/ces/internal/protocol"
)

const testSHA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

type fakeUpstream struct {
	rel     *discover.Release
	err     error
	calls   int
	install catalog.InstallDesc
}

func (f *fakeUpstream) Check(_ context.Context, _ catalog.Source, install catalog.InstallDesc, _ string) (*discover.Release, []string, error) {
	f.calls++
	f.install = install
	return f.rel, nil, f.err
}

func seed(t *testing.T) (*store.Store, store.Tool) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "ces.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	plain, hash, prefix := auth.NewDeviceToken()
	if _, err := st.CreateDeviceToken(ctx, store.DeviceTokenInput{ID: "tok_1", Hash: hash, Prefix: prefix, Name: "mbp"}, "admin"); err != nil {
		t.Fatalf("token: %v", err)
	}
	tok, _ := st.AuthenticateDeviceToken(ctx, auth.HashToken(plain))
	m, err := st.ResolveMachineForSync(ctx, tok.ID, protocol.MachineInfo{InstallID: "i1", Name: "mbp", OS: "darwin", Arch: "arm64"})
	if err != nil {
		t.Fatalf("machine: %v", err)
	}
	_ = m
	tool, err := st.CreateTool(ctx, store.CreateToolInput{
		Name: "codex", Driver: "release",
		Source:  catalog.Source{Type: "github_release", Repo: "openai/codex"},
		Install: catalog.InstallDesc{Driver: "release", Command: "codex", Dir: "/usr/local/bin"},
		Track:   "latest", Channel: "stable", Enabled: true, Targets: store.ToolTargets{Mode: "all"},
		Version: store.ToolVersionInput{Version: "0.177.4", Status: "ready", UpstreamTag: "rust-v0.177.4", Assets: []store.AssetInput{{OS: "darwin", Arch: "arm64", URL: "https://example.com/0.177.4.tar.gz", Filename: "codex-aarch64-apple-darwin.tar.gz", SHA256: testSHA}}, Candidates: []store.AssetInput{
			{OS: "darwin", Arch: "arm64", URL: "https://example.com/0.177.4.tar.gz", Filename: "codex-aarch64-apple-darwin.tar.gz", SHA256: testSHA},
			{OS: "darwin", Arch: "arm64", URL: "https://example.com/app-server-0.177.4.tar.gz", Filename: "codex-app-server-aarch64-apple-darwin.tar.gz", SHA256: testSHA},
		}},
		SetDesired: true,
	}, "admin")
	if err != nil {
		t.Fatalf("create tool: %v", err)
	}
	return st, tool
}

func release(version, sha string) *discover.Release {
	return &discover.Release{
		Version: version,
		Tag:     "rust-v" + version,
		URL:     "https://github.com/openai/codex/releases/tag/rust-v" + version,
		Assets: []discover.Asset{{
			OS: "darwin", Arch: "arm64", URL: "https://example.com/codex-" + version + ".tar.gz",
			Filename: "codex-aarch64-apple-darwin.tar.gz", SHA256: sha, Format: "tar.gz",
		}},
	}
}

func TestCheckToolPromotesNewVersion(t *testing.T) {
	ctx := context.Background()
	st, tool := seed(t)
	chk := &Checker{Store: st, Upstream: &fakeUpstream{rel: release("0.178.0", testSHA)}}
	if err := chk.CheckTool(ctx, tool.ID); err != nil {
		t.Fatalf("check: %v", err)
	}
	got, _ := st.GetTool(ctx, tool.ID)
	if got.DesiredVersion != "0.178.0" {
		t.Fatalf("desired = %q, want 0.178.0", got.DesiredVersion)
	}
	if got.LastCheckStatus != "ok" {
		t.Fatalf("last_check_status = %q", got.LastCheckStatus)
	}
	events, _ := st.ListAudit(ctx, 20)
	found := false
	for _, ev := range events {
		if ev.Action == "version.auto_promote" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected version.auto_promote audit, got %+v", events)
	}
}

func TestCheckToolFailureKeepsDesiredVersion(t *testing.T) {
	ctx := context.Background()
	st, tool := seed(t)
	chk := &Checker{Store: st, Upstream: &fakeUpstream{err: errors.New("upstream down")}}
	if err := chk.CheckTool(ctx, tool.ID); err == nil {
		t.Fatal("expected error")
	}
	got, _ := st.GetTool(ctx, tool.ID)
	if got.DesiredVersion != "0.177.4" {
		t.Fatalf("desired changed after failure: %q", got.DesiredVersion)
	}
	if got.LastCheckStatus != "error" || got.LastCheckError == "" {
		t.Fatalf("check status = %q err = %q", got.LastCheckStatus, got.LastCheckError)
	}
	versions, _ := st.ListToolVersions(ctx, tool.ID)
	if len(versions) != 1 {
		t.Fatalf("failure must not add versions: %+v", versions)
	}
}

func TestCheckToolBlockedMissingSHAKeepsDesired(t *testing.T) {
	ctx := context.Background()
	st, tool := seed(t)
	chk := &Checker{Store: st, Upstream: &fakeUpstream{rel: release("0.178.0", "")}}
	if err := chk.CheckTool(ctx, tool.ID); err != nil {
		t.Fatalf("check: %v", err)
	}
	got, _ := st.GetTool(ctx, tool.ID)
	if got.DesiredVersion != "0.177.4" {
		t.Fatalf("blocked version must not be promoted: %q", got.DesiredVersion)
	}
	if got.LatestVersion != "0.178.0" || got.LatestStatus != "blocked" || got.LatestBlockReason == "" {
		t.Fatalf("latest status: %+v", got)
	}
}

func TestCheckToolPinnedDoesNotPromote(t *testing.T) {
	ctx := context.Background()
	st, tool := seed(t)
	if _, err := st.SetToolTrack(ctx, tool.ID, "pinned", "admin"); err != nil {
		t.Fatalf("pin: %v", err)
	}
	chk := &Checker{Store: st, Upstream: &fakeUpstream{rel: release("0.178.0", testSHA)}}
	if err := chk.CheckTool(ctx, tool.ID); err != nil {
		t.Fatalf("check: %v", err)
	}
	got, _ := st.GetTool(ctx, tool.ID)
	if got.DesiredVersion != "0.177.4" {
		t.Fatalf("pinned tool changed desired version: %q", got.DesiredVersion)
	}
	if got.LatestVersion != "0.178.0" {
		t.Fatalf("latest should still update for pinned tool: %q", got.LatestVersion)
	}
}

func TestCheckToolBlockedMissingPlatformAsset(t *testing.T) {
	ctx := context.Background()
	st, tool := seed(t)
	plain, hash, prefix := auth.NewDeviceToken()
	_ = plain
	if _, err := st.CreateDeviceToken(ctx, store.DeviceTokenInput{ID: "tok_2", Hash: hash, Prefix: prefix, Name: "linux"}, "admin"); err != nil {
		t.Fatalf("token: %v", err)
	}
	hwHash := auth.HashToken("dummy")
	_ = hwHash
	// Add a linux machine directly via a token binding.
	_, _ = st.CreateDeviceToken(ctx, store.DeviceTokenInput{ID: "tok_3", Hash: auth.HashToken("linux-token"), Prefix: "ces_dev_lnx", Name: "linux"}, "admin")
	tok, err := st.AuthenticateDeviceToken(ctx, auth.HashToken("linux-token"))
	if err != nil {
		t.Fatalf("auth linux token: %v", err)
	}
	if _, err := st.ResolveMachineForSync(ctx, tok.ID, protocol.MachineInfo{InstallID: "i2", Name: "linux", OS: "linux", Arch: "amd64"}); err != nil {
		t.Fatalf("linux machine: %v", err)
	}
	chk := &Checker{Store: st, Upstream: &fakeUpstream{rel: release("0.178.0", testSHA)}}
	if err := chk.CheckTool(ctx, tool.ID); err != nil {
		t.Fatalf("check: %v", err)
	}
	got, _ := st.GetTool(ctx, tool.ID)
	if got.DesiredVersion != "0.177.4" {
		t.Fatalf("missing linux asset must block promotion: %q", got.DesiredVersion)
	}
	if got.LatestStatus != "blocked" || got.LatestBlockReason == "" {
		t.Fatalf("latest = %+v", got)
	}
}

func TestCheckToolNoUpstream(t *testing.T) {
	ctx := context.Background()
	st, tool := seed(t)
	chk := &Checker{Store: st, Upstream: &fakeUpstream{err: discover.ErrNoUpstream}}
	if err := chk.CheckTool(ctx, tool.ID); err != nil {
		t.Fatalf("ErrNoUpstream should not fail: %v", err)
	}
	got, _ := st.GetTool(ctx, tool.ID)
	if got.LastCheckStatus != "unsupported" {
		t.Fatalf("last_check_status = %q", got.LastCheckStatus)
	}
}

func TestCheckToolPassesPreferencesAndPersistsCandidates(t *testing.T) {
	ctx := context.Background()
	st, tool := seed(t)
	if _, err := st.ChoosePlatformAsset(ctx, tool.ID, store.AssetChoice{
		Platform: "darwin/arm64",
		URL:      "https://example.com/app-server-0.177.4.tar.gz",
	}, "admin"); err != nil {
		t.Fatalf("save asset preference: %v", err)
	}
	rel := release("0.178.0", testSHA)
	rel.Candidates = []discover.Asset{rel.Assets[0], {
		OS: "darwin", Arch: "arm64", URL: "https://example.com/app-server-0.178.0.tar.gz",
		Filename: "codex-app-server-aarch64-apple-darwin.tar.gz", SHA256: testSHA, Format: "tar.gz", NeedsChoice: true,
	}}
	rel.Candidates[0].NeedsChoice = true
	upstream := &fakeUpstream{rel: rel}
	chk := &Checker{Store: st, Upstream: upstream}
	if err := chk.CheckTool(ctx, tool.ID); err != nil {
		t.Fatalf("check: %v", err)
	}
	if got := upstream.install.AssetPreferences["darwin/arm64"]; got != "codex-app-server-$TRIPLE.tar.gz" {
		t.Fatalf("check install preferences = %+v", upstream.install.AssetPreferences)
	}
	version, err := st.GetToolVersionByNumber(ctx, tool.ID, "0.178.0")
	if err != nil {
		t.Fatalf("get new version: %v", err)
	}
	if len(version.Candidates) != 2 {
		t.Fatalf("candidates = %+v, want 2", version.Candidates)
	}
	for _, candidate := range version.Candidates {
		if !candidate.NeedsChoice {
			t.Fatalf("checker dropped needs_choice: %+v", version.Candidates)
		}
	}
}
