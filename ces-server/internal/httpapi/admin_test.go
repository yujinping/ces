package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yujinping/ces/ces-server/internal/auth"
	"github.com/yujinping/ces/ces-server/internal/discover"
	"github.com/yujinping/ces/ces-server/internal/store"
	"github.com/yujinping/ces/internal/protocol"
)

type toolSummaryResp struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Driver         string   `json:"driver"`
	DesiredVersion string   `json:"desired_version"`
	LatestVersion  string   `json:"latest_version"`
	Track          string   `json:"track"`
	Targets        []string `json:"targets"`
	AllMachines    bool     `json:"all_machines"`
	LastCheckedAt  *string  `json:"last_checked_at"`
	Status         string   `json:"status"`
	StatusReason   string   `json:"status_reason"`
	Enabled        bool     `json:"enabled"`
}

type toolDetailResp struct {
	toolSummaryResp
	Source struct {
		Kind    string `json:"kind"`
		URL     string `json:"url"`
		Repo    string `json:"repo"`
		Package string `json:"package"`
		Formula string `json:"formula"`
	} `json:"source"`
	Install struct {
		Command        string `json:"command"`
		TagTemplate    string `json:"tag_template"`
		AssetTemplate  string `json:"asset_template"`
		ChecksumSource string `json:"checksum_source"`
	} `json:"install"`
	Versions []struct {
		Version      string `json:"version"`
		Tag          string `json:"tag"`
		DiscoveredAt string `json:"discovered_at"`
		ChecksumOK   bool   `json:"checksum_ok"`
		Desired      bool   `json:"desired"`
	} `json:"versions"`
	Assets []struct {
		Platform string `json:"platform"`
		URL      string `json:"url"`
		Filename string `json:"filename"`
		SHA256   string `json:"sha256"`
		Format   string `json:"format"`
		Selected bool   `json:"selected"`
	} `json:"assets"`
	AssetCandidates []struct {
		Platform    string `json:"platform"`
		URL         string `json:"url"`
		Filename    string `json:"filename"`
		SHA256      string `json:"sha256"`
		Format      string `json:"format"`
		Entry       string `json:"entry"`
		Selected    bool   `json:"selected"`
		NeedsChoice bool   `json:"needs_choice"`
	} `json:"asset_candidates"`
}

type tokenListResp struct {
	Tokens []struct {
		ID          string  `json:"id"`
		Name        string  `json:"name"`
		MachineID   *string `json:"machine_id"`
		MachineName string  `json:"machine_name"`
		Group       string  `json:"group"`
		CreatedAt   string  `json:"created_at"`
		LastUsedAt  *string `json:"last_used_at"`
		RevokedAt   *string `json:"revoked_at"`
		Status      string  `json:"status"`
	} `json:"tokens"`
}

type machinesResp struct {
	Machines []struct {
		ID            string  `json:"id"`
		Name          string  `json:"name"`
		Hostname      string  `json:"hostname"`
		OS            string  `json:"os"`
		Arch          string  `json:"arch"`
		ClientVersion string  `json:"client_version"`
		Group         string  `json:"group"`
		LastSeenAt    *string `json:"last_seen_at"`
		LastSync      *struct {
			ID            string  `json:"id"`
			MachineName   string  `json:"machine_name"`
			StartedAt     string  `json:"started_at"`
			FinishedAt    *string `json:"finished_at"`
			Status        string  `json:"status"`
			FailureReason string  `json:"failure_reason"`
		} `json:"last_sync"`
		Inventory []struct {
			Kind    string `json:"kind"`
			ID      string `json:"id"`
			Version string `json:"version"`
			Path    string `json:"path"`
			Managed bool   `json:"managed"`
		} `json:"inventory"`
		Drift []struct {
			ToolID           string `json:"tool_id"`
			ToolName         string `json:"tool_name"`
			DesiredVersion   string `json:"desired_version"`
			InstalledVersion string `json:"installed_version"`
			Reason           string `json:"reason"`
			Blocked          bool   `json:"blocked"`
		} `json:"drift"`
	} `json:"machines"`
}

type overviewResp struct {
	MachineCount       int `json:"machine_count"`
	OnlineMachineCount int `json:"online_machine_count"`
	DriftedTools       []struct {
		ID             string `json:"id"`
		Name           string `json:"name"`
		DesiredVersion string `json:"desired_version"`
		Reason         string `json:"reason"`
	} `json:"drifted_tools"`
	RecentFailures []struct {
		MachineName string `json:"machine_name"`
		ToolName    string `json:"tool_name"`
		Reason      string `json:"reason"`
		At          string `json:"at"`
	} `json:"recent_failures"`
	RecentSyncs []struct {
		ID          string `json:"id"`
		MachineName string `json:"machine_name"`
		StartedAt   string `json:"started_at"`
		Status      string `json:"status"`
	} `json:"recent_syncs"`
}

func githubReleasesFixture() string {
	return `<a href="/openai/codex/releases/tag/rust-v0.177.4">rust-v0.177.4</a><a href="/openai/codex/releases/tag/rust-v0.177.0">rust-v0.177.0</a>`
}

func githubAssetsFixture() string {
	return `<a href="/openai/codex/releases/download/rust-v0.177.4/codex-aarch64-apple-darwin.tar.gz"><span>codex-aarch64-apple-darwin.tar.gz</span></a><clipboard-copy value="sha256:` + testSHA + `"></clipboard-copy>` +
		`<a href="/openai/codex/releases/download/rust-v0.177.4/codex-app-server-aarch64-apple-darwin.tar.gz"><span>codex-app-server-aarch64-apple-darwin.tar.gz</span></a><clipboard-copy value="sha256:` + testSHA + `"></clipboard-copy>` +
		`<a href="/openai/codex/releases/download/rust-v0.177.4/codex-x86_64-unknown-linux-musl.tar.gz"><span>codex-x86_64-unknown-linux-musl.tar.gz</span></a><clipboard-copy value="sha256:` + testSHA + `"></clipboard-copy>`
}

func draftPayload() map[string]any {
	return map[string]any{
		"url":             "https://github.com/openai/codex",
		"driver":          "release",
		"source":          "openai/codex",
		"latest_version":  "0.177.4",
		"tag_template":    "rust-v$VERSION",
		"asset_template":  "codex-$TRIPLE.tar.gz",
		"checksum_source": "GitHub release page sha256 digest",
		"command":         "codex",
		"track":           "latest",
		"pinned_version":  "",
		"all_machines":    true,
		"targets":         []string{},
		"warnings":        []string{},
		"asset_ambiguous": false,
		"assets": []map[string]any{{
			"id": "darwin-arm64", "platform": "darwin/arm64",
			"filename": "codex-aarch64-apple-darwin.tar.gz",
			"url":      "https://github.com/openai/codex/releases/download/rust-v0.177.4/codex-aarch64-apple-darwin.tar.gz",
			"sha256":   testSHA, "selected": true,
		}},
	}
}

func TestAdminToolsListEmptyWrapper(t *testing.T) {
	env := newTestEnv(t)
	cookies, _ := env.login()
	rec := env.adminDo(http.MethodGet, "/api/admin/tools", nil, cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list tools status = %d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Tools []toolSummaryResp `json:"tools"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if out.Tools == nil || len(out.Tools) != 0 {
		t.Fatalf("tools = %#v, want empty array", out.Tools)
	}
}

func TestAdminDiscoverReturnsDraftWithoutPersisting(t *testing.T) {
	env := newTestEnv(t)
	env.fetcher.setGitHubFixture()
	cookies, csrf := env.login()

	rec := env.adminDo(http.MethodPost, "/api/admin/discover", map[string]string{"url": "https://github.com/openai/codex"}, cookies, csrf)
	if rec.Code != http.StatusOK {
		t.Fatalf("discover status = %d body=%s", rec.Code, rec.Body.String())
	}
	var draft discover.Draft
	if err := json.Unmarshal(rec.Body.Bytes(), &draft); err != nil {
		t.Fatalf("decode draft: %v", err)
	}
	if draft.Driver != "release" || draft.Source != "openai/codex" || draft.LatestVersion != "0.177.4" {
		t.Fatalf("draft = %+v", draft)
	}
	if draft.Command != "codex" || draft.TagTemplate != "rust-v$VERSION" || draft.ChecksumSource == "none" {
		t.Fatalf("draft metadata = %+v", draft)
	}
	if len(draft.Assets) == 0 || !draft.Assets[0].Selected || draft.Assets[0].SHA256 != testSHA {
		t.Fatalf("draft assets = %+v", draft.Assets)
	}

	rec = env.adminDo(http.MethodGet, "/api/admin/tools", nil, cookies, "")
	var listed struct {
		Tools []toolSummaryResp `json:"tools"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &listed)
	if len(listed.Tools) != 0 {
		t.Fatalf("discover persisted tools: %+v", listed.Tools)
	}

	rec = env.adminDo(http.MethodPost, "/api/admin/discover", map[string]string{"url": "ftp://example.com/x"}, cookies, csrf)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid discover url status = %d, want 400", rec.Code)
	}
}

func TestAdminCreateToolFromDraft(t *testing.T) {
	env := newTestEnv(t)
	env.fetcher.setGitHubFixture()
	cookies, csrf := env.login()

	rec := env.adminDo(http.MethodPost, "/api/admin/discover", map[string]string{"url": "https://github.com/openai/codex"}, cookies, csrf)
	if rec.Code != http.StatusOK {
		t.Fatalf("discover status = %d body=%s", rec.Code, rec.Body.String())
	}
	var draft discover.Draft
	if err := json.Unmarshal(rec.Body.Bytes(), &draft); err != nil {
		t.Fatalf("decode draft: %v", err)
	}

	rec = env.adminDo(http.MethodPost, "/api/admin/tools", draft, cookies, csrf)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create tool status = %d body=%s", rec.Code, rec.Body.String())
	}
	var detail toolDetailResp
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail.ID != "codex" || detail.Name != "codex" || detail.Driver != "release" {
		t.Fatalf("detail identity = %+v", detail)
	}
	if detail.DesiredVersion != "0.177.4" || detail.LatestVersion != "0.177.4" || detail.Track != "latest" || !detail.AllMachines || !detail.Enabled {
		t.Fatalf("detail fields = %+v", detail.toolSummaryResp)
	}
	if detail.Source.Kind != "github" || detail.Source.Repo != "openai/codex" {
		t.Fatalf("detail source = %+v", detail.Source)
	}
	if detail.Install.Command != "codex" || detail.Install.TagTemplate != "rust-v$VERSION" || detail.Install.ChecksumSource != "GitHub release page sha256 digest" {
		t.Fatalf("detail install = %+v", detail.Install)
	}
	if len(detail.Versions) != 1 || detail.Versions[0].Version != "0.177.4" || !detail.Versions[0].Desired || !detail.Versions[0].ChecksumOK {
		t.Fatalf("detail versions = %+v", detail.Versions)
	}
	if len(detail.Assets) != 2 {
		t.Fatalf("detail assets = %+v", detail.Assets)
	}
	if len(detail.AssetCandidates) != 3 {
		t.Fatalf("detail candidates = %+v, want 3", detail.AssetCandidates)
	}
	selectedCandidates := 0
	for _, candidate := range detail.AssetCandidates {
		if candidate.Selected {
			selectedCandidates++
		}
	}
	if selectedCandidates != 2 {
		t.Fatalf("selected candidates = %d, want one per platform", selectedCandidates)
	}
	if detail.Status != "ok" {
		t.Fatalf("detail status = %q", detail.Status)
	}

	audit, err := env.store.ListAudit(context.Background(), 20)
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}
	if !hasAudit(audit, "tool.create") {
		t.Fatalf("missing tool.create audit: %+v", audit)
	}

	rec = env.adminDo(http.MethodPost, "/api/admin/tools", draft, cookies, csrf)
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate create status = %d, want 409", rec.Code)
	}

	rec = env.adminDo(http.MethodGet, "/api/admin/tools/codex", nil, cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get tool status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.adminDo(http.MethodGet, "/api/admin/tools/missing", nil, cookies, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get missing tool status = %d, want 404", rec.Code)
	}
}

func TestAdminChoosePlatformAssetPersistsPreferenceAndAffectsCheck(t *testing.T) {
	env := newTestEnv(t)
	env.fetcher.setGitHubFixture()
	cookies, csrf := env.login()

	rec := env.adminDo(http.MethodPost, "/api/admin/discover", map[string]string{"url": "https://github.com/openai/codex"}, cookies, csrf)
	if rec.Code != http.StatusOK {
		t.Fatalf("discover status = %d body=%s", rec.Code, rec.Body.String())
	}
	var draft discover.Draft
	if err := json.Unmarshal(rec.Body.Bytes(), &draft); err != nil {
		t.Fatalf("decode draft: %v", err)
	}
	for i := range draft.Assets {
		draft.Assets[i].NeedsChoice = true
	}
	rec = env.adminDo(http.MethodPost, "/api/admin/tools", draft, cookies, csrf)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.adminDo(http.MethodGet, "/api/admin/tools/codex", nil, cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get tool status = %d body=%s", rec.Code, rec.Body.String())
	}
	var beforeChoice toolDetailResp
	if err := json.Unmarshal(rec.Body.Bytes(), &beforeChoice); err != nil {
		t.Fatalf("decode before choice: %v", err)
	}
	for _, candidate := range beforeChoice.AssetCandidates {
		if !candidate.NeedsChoice {
			t.Fatalf("candidate should initially need choice: %+v", candidate)
		}
	}

	altURL := "https://github.com/openai/codex/releases/download/rust-v0.177.4/codex-app-server-aarch64-apple-darwin.tar.gz"
	rec = env.adminDo(http.MethodPost, "/api/admin/tools/codex/asset-choice", map[string]string{
		"platform": "darwin/arm64",
		"url":      altURL,
	}, cookies, csrf)
	if rec.Code != http.StatusOK {
		t.Fatalf("asset-choice status = %d body=%s", rec.Code, rec.Body.String())
	}
	var detail toolDetailResp
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	selectedByPlatform := map[string]string{}
	for _, asset := range detail.Assets {
		selectedByPlatform[asset.Platform] = asset.URL
	}
	if selectedByPlatform["darwin/arm64"] != altURL {
		t.Fatalf("darwin asset = %q, want preferred %q", selectedByPlatform["darwin/arm64"], altURL)
	}
	if selectedByPlatform["linux/amd64"] != "https://github.com/openai/codex/releases/download/rust-v0.177.4/codex-x86_64-unknown-linux-musl.tar.gz" {
		t.Fatalf("linux asset changed: %q", selectedByPlatform["linux/amd64"])
	}
	selectedCandidates := 0
	for _, candidate := range detail.AssetCandidates {
		if candidate.Selected {
			selectedCandidates++
		}
		if candidate.Platform == "darwin/arm64" && candidate.NeedsChoice {
			t.Fatalf("confirmed platform still needs choice: %+v", candidate)
		}
		if candidate.Platform == "linux/amd64" && !candidate.NeedsChoice {
			t.Fatalf("other platform lost needs_choice: %+v", candidate)
		}
		if candidate.Platform == "darwin/arm64" && candidate.URL == altURL && !candidate.Selected {
			t.Fatalf("chosen candidate is not marked selected: %+v", candidate)
		}
	}
	if selectedCandidates != 2 {
		t.Fatalf("selected candidates = %d, want 2", selectedCandidates)
	}

	stored, err := env.store.GetTool(context.Background(), "codex")
	if err != nil {
		t.Fatalf("get stored tool: %v", err)
	}
	if got := stored.Install.AssetPreferences["darwin/arm64"]; got != "codex-app-server-$TRIPLE.tar.gz" {
		t.Fatalf("asset preference = %q", got)
	}
	if _, exists := stored.Install.AssetPreferences["linux/amd64"]; exists {
		t.Fatalf("unexpected linux preference: %+v", stored.Install.AssetPreferences)
	}
	audit, _ := env.store.ListAudit(context.Background(), 30)
	if !hasAudit(audit, "tool.asset_choice") {
		t.Fatalf("missing tool.asset_choice audit: %+v", audit)
	}

	// A later upstream check keeps the chosen naming template for this platform.
	env.fetcher.responses["https://github.com/openai/codex/releases"] = &discover.Response{
		FinalURL: "https://github.com/openai/codex/releases", Status: http.StatusOK,
		Body: []byte(githubReleasesFixture() + `<a href="/openai/codex/releases/tag/rust-v0.178.0">rust-v0.178.0</a>`),
	}
	env.fetcher.responses["https://github.com/openai/codex/releases/expanded_assets/rust-v0.178.0"] = &discover.Response{
		FinalURL: "https://github.com/openai/codex/releases/expanded_assets/rust-v0.178.0", Status: http.StatusOK,
		Body: []byte(strings.ReplaceAll(githubAssetsFixture(), "rust-v0.177.4", "rust-v0.178.0")),
	}
	release, _, err := env.server.discoverer.Check(context.Background(), stored.Source, stored.Install, stored.Channel)
	if err != nil {
		t.Fatalf("later check: %v", err)
	}
	foundPreferred := false
	for _, asset := range release.Assets {
		if asset.OS == "darwin" && asset.Arch == "arm64" {
			foundPreferred = strings.Contains(asset.Filename, "codex-app-server-")
		}
	}
	if !foundPreferred {
		t.Fatalf("later check did not use preference: %+v", release.Assets)
	}

	for _, body := range []map[string]string{
		{"platform": "darwin/arm64", "url": "https://example.com/not-a-candidate.tar.gz"},
		{"platform": "", "url": altURL},
	} {
		rec = env.adminDo(http.MethodPost, "/api/admin/tools/codex/asset-choice", body, cookies, csrf)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("bad asset choice %+v status = %d body=%s", body, rec.Code, rec.Body.String())
		}
	}
}

func TestAdminCreateToolValidation(t *testing.T) {
	env := newTestEnv(t)
	cookies, csrf := env.login()

	noSHA := draftPayload()
	noSHA["assets"] = []map[string]any{{
		"id": "darwin-arm64", "platform": "darwin/arm64", "filename": "codex.tar.gz",
		"url": "https://github.com/openai/codex/releases/download/v1/codex.tar.gz", "selected": true,
	}}
	rec := env.adminDo(http.MethodPost, "/api/admin/tools", noSHA, cookies, csrf)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing sha256 status = %d, want 400 body=%s", rec.Code, rec.Body.String())
	}

	noAssets := draftPayload()
	noAssets["assets"] = []map[string]any{}
	rec = env.adminDo(http.MethodPost, "/api/admin/tools", noAssets, cookies, csrf)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("no selected assets status = %d, want 400 body=%s", rec.Code, rec.Body.String())
	}

	badVersion := draftPayload()
	badVersion["latest_version"] = "not-a-version"
	rec = env.adminDo(http.MethodPost, "/api/admin/tools", badVersion, cookies, csrf)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad version status = %d, want 400 body=%s", rec.Code, rec.Body.String())
	}

	badDriver := draftPayload()
	badDriver["driver"] = "shell"
	rec = env.adminDo(http.MethodPost, "/api/admin/tools", badDriver, cookies, csrf)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad driver status = %d, want 400 body=%s", rec.Code, rec.Body.String())
	}
}

func TestAdminCreatePinnedToolUsesPinnedVersion(t *testing.T) {
	env := newTestEnv(t)
	cookies, csrf := env.login()
	body := draftPayload()
	body["track"] = "pinned"
	body["pinned_version"] = "0.177.0"
	body["all_machines"] = false
	body["targets"] = []string{"mbp"}
	rec := env.adminDo(http.MethodPost, "/api/admin/tools", body, cookies, csrf)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d body=%s", rec.Code, rec.Body.String())
	}
	var detail toolDetailResp
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	if detail.DesiredVersion != "0.177.0" || detail.Track != "pinned" || detail.AllMachines {
		t.Fatalf("pinned detail = %+v", detail.toolSummaryResp)
	}
	if len(detail.Targets) != 1 || detail.Targets[0] != "mbp" {
		t.Fatalf("targets = %+v", detail.Targets)
	}
}

func TestAdminPatchToolPinsRollbackAndUpdatesTargets(t *testing.T) {
	env := newTestEnv(t)
	tool := env.seedTool("codex", store.ToolTargets{Mode: "all"}, []store.AssetInput{
		releaseAsset("darwin", "arm64", "codex.tar.gz"),
	}, "0.177.4")
	ctx := context.Background()
	if _, _, err := env.store.UpsertToolVersion(ctx, tool.ID, store.ToolVersionInput{
		Version: "0.177.0", Assets: []store.AssetInput{releaseAsset("darwin", "arm64", "codex.tar.gz")},
	}, "test"); err != nil {
		t.Fatalf("add old version: %v", err)
	}
	cookies, csrf := env.login()

	// Rollback to an older version pins the tool and audits version.rollback.
	rec := env.adminDo(http.MethodPatch, "/api/admin/tools/codex", map[string]any{"desired_version": "0.177.0"}, cookies, csrf)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch desired_version status = %d body=%s", rec.Code, rec.Body.String())
	}
	var detail toolDetailResp
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	if detail.DesiredVersion != "0.177.0" || detail.Track != "pinned" {
		t.Fatalf("after rollback = %+v", detail.toolSummaryResp)
	}
	audit, _ := env.store.ListAudit(ctx, 30)
	if !hasAudit(audit, "version.rollback") {
		t.Fatalf("missing version.rollback audit: %+v", audit)
	}

	// Manual set to a newer version is version.manual_set.
	rec = env.adminDo(http.MethodPatch, "/api/admin/tools/codex", map[string]any{"desired_version": "0.177.4"}, cookies, csrf)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch desired_version status = %d body=%s", rec.Code, rec.Body.String())
	}
	audit, _ = env.store.ListAudit(ctx, 30)
	if !hasAudit(audit, "version.manual_set") {
		t.Fatalf("missing version.manual_set audit: %+v", audit)
	}

	// Unknown version is rejected.
	rec = env.adminDo(http.MethodPatch, "/api/admin/tools/codex", map[string]any{"desired_version": "9.9.9"}, cookies, csrf)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("patch unknown version status = %d, want 400", rec.Code)
	}

	// Track change and targets.
	rec = env.adminDo(http.MethodPatch, "/api/admin/tools/codex", map[string]any{"track": "latest"}, cookies, csrf)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch track status = %d body=%s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	if detail.Track != "latest" {
		t.Fatalf("track = %q", detail.Track)
	}

	rec = env.adminDo(http.MethodPatch, "/api/admin/tools/codex", map[string]any{"all_machines": false, "targets": []string{"mbp", "mbp2"}}, cookies, csrf)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch targets status = %d body=%s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	if detail.AllMachines || len(detail.Targets) != 2 {
		t.Fatalf("targets after patch = all=%v targets=%v", detail.AllMachines, detail.Targets)
	}

	rec = env.adminDo(http.MethodPatch, "/api/admin/tools/codex", map[string]any{"enabled": false}, cookies, csrf)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch enabled status = %d body=%s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	if detail.Enabled {
		t.Fatalf("enabled should be false")
	}

	rec = env.adminDo(http.MethodDelete, "/api/admin/tools/codex", nil, cookies, csrf)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete tool status = %d, want 204", rec.Code)
	}
	rec = env.adminDo(http.MethodGet, "/api/admin/tools/codex", nil, cookies, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get deleted tool status = %d, want 404", rec.Code)
	}
}

func TestAdminTokensCreateOnceListRevoke(t *testing.T) {
	env := newTestEnv(t)
	cookies, csrf := env.login()

	rec := env.adminDo(http.MethodPost, "/api/admin/tokens", map[string]string{"name": "mbp", "group": "office"}, cookies, csrf)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create token status = %d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		Token  tokenListResp `json:"token"`
		Secret string        `json:"secret"`
	}
	// Token is a single object, not a list; decode into a local struct.
	var createdRaw struct {
		Token struct {
			ID        string  `json:"id"`
			Name      string  `json:"name"`
			Group     string  `json:"group"`
			MachineID *string `json:"machine_id"`
			CreatedAt string  `json:"created_at"`
			Status    string  `json:"status"`
		} `json:"token"`
		Secret string `json:"secret"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &createdRaw); err != nil {
		t.Fatalf("decode created: %v", err)
	}
	if createdRaw.Secret == "" || len(createdRaw.Secret) < len(auth.DeviceTokenPrefix) {
		t.Fatalf("secret = %q", createdRaw.Secret)
	}
	if createdRaw.Token.Status != "active" || createdRaw.Token.Name != "mbp" || createdRaw.Token.Group != "office" {
		t.Fatalf("created token = %+v", createdRaw.Token)
	}
	if createdRaw.Token.MachineID != nil {
		t.Fatalf("new token should be unbound: %+v", createdRaw.Token)
	}
	_ = created

	rec = env.adminDo(http.MethodGet, "/api/admin/tokens", nil, cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list tokens status = %d body=%s", rec.Code, rec.Body.String())
	}
	var listed tokenListResp
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode tokens: %v", err)
	}
	if len(listed.Tokens) != 1 || listed.Tokens[0].ID != createdRaw.Token.ID || listed.Tokens[0].Status != "active" {
		t.Fatalf("listed tokens = %+v", listed.Tokens)
	}
	if rec.Body.String() == "" || jsonContains(rec.Body.String(), createdRaw.Secret) || jsonContains(rec.Body.String(), auth.HashToken(createdRaw.Secret)) {
		t.Fatalf("token list leaked secret/hash: %s", rec.Body.String())
	}
	if listed.Tokens[0].LastUsedAt != nil || listed.Tokens[0].RevokedAt != nil {
		t.Fatalf("fresh token timestamps = %+v", listed.Tokens[0])
	}

	rec = env.adminDo(http.MethodDelete, "/api/admin/tokens/"+createdRaw.Token.ID, nil, cookies, csrf)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("revoke token status = %d, want 204 body=%s", rec.Code, rec.Body.String())
	}
	rec = env.adminDo(http.MethodGet, "/api/admin/tokens", nil, cookies, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &listed)
	if len(listed.Tokens) != 1 || listed.Tokens[0].Status != "revoked" || listed.Tokens[0].RevokedAt == nil {
		t.Fatalf("revoked token = %+v", listed.Tokens)
	}
	rec = env.adminDo(http.MethodDelete, "/api/admin/tokens/tok_missing", nil, cookies, csrf)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("revoke missing token status = %d, want 404", rec.Code)
	}
}

func TestAdminMachinesInventoryDriftAndRunMapping(t *testing.T) {
	env := newTestEnv(t)
	env.seedTool("codex", store.ToolTargets{Mode: "all"}, []store.AssetInput{
		releaseAsset("darwin", "arm64", "codex.tar.gz"),
	}, "0.177.4")
	_, plain := env.createDeviceToken("mbp", "office")

	body := syncBody("install-1", "mbp", "darwin", "arm64", "0.8.0")
	body["inventory"] = []any{map[string]any{
		"kind": "tool", "id": "codex", "version": "0.177.0", "path": "/usr/local/bin/codex", "managed": true,
	}}
	rec := env.do(http.MethodPost, "/api/v1/sync", body, bearer(plain))
	if rec.Code != http.StatusOK {
		t.Fatalf("sync status = %d body=%s", rec.Code, rec.Body.String())
	}
	stateID := decodeSync(t, rec.Body.Bytes()).StateID

	cookies, _ := env.login()
	rec = env.adminDo(http.MethodGet, "/api/admin/machines", nil, cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("machines status = %d body=%s", rec.Code, rec.Body.String())
	}
	var machines machinesResp
	if err := json.Unmarshal(rec.Body.Bytes(), &machines); err != nil {
		t.Fatalf("decode machines: %v", err)
	}
	if len(machines.Machines) != 1 {
		t.Fatalf("machines = %+v", machines.Machines)
	}
	m := machines.Machines[0]
	if m.Name != "mbp" || m.Group != "office" || m.OS != "darwin" || m.Arch != "arm64" || m.ClientVersion != "0.8.0" {
		t.Fatalf("machine = %+v", m)
	}
	if m.LastSync == nil || m.LastSync.Status != "running" {
		t.Fatalf("pending run should map to running: %+v", m.LastSync)
	}
	if len(m.Inventory) != 1 || m.Inventory[0].ID != "codex" || m.Inventory[0].Version != "0.177.0" {
		t.Fatalf("inventory = %+v", m.Inventory)
	}
	if len(m.Drift) != 1 || m.Drift[0].ToolID != "codex" || m.Drift[0].InstalledVersion != "0.177.0" || m.Drift[0].DesiredVersion != "0.177.4" || m.Drift[0].Reason == "" {
		t.Fatalf("drift = %+v", m.Drift)
	}

	// Failed report maps to failed with failure_reason.
	report := map[string]any{
		"api_version": protocol.APIVersion,
		"state_id":    stateID,
		"results": []map[string]any{{
			"surface": "tool", "kind": "tool", "id": "codex", "action": "upgrade",
			"to": "0.177.4", "status": "failed", "reason": "sha256 mismatch",
		}},
	}
	rec = env.do(http.MethodPost, "/api/v1/sync/report", report, bearer(plain))
	if rec.Code != http.StatusOK {
		t.Fatalf("report status = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.adminDo(http.MethodGet, "/api/admin/machines", nil, cookies, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &machines)
	m = machines.Machines[0]
	if m.LastSync == nil || m.LastSync.Status != "failed" || m.LastSync.FailureReason == "" {
		t.Fatalf("failed run mapping = %+v", m.LastSync)
	}
	if m.LastSync.FinishedAt == nil {
		t.Fatalf("failed run missing finished_at")
	}

	// A timed-out pending run maps to failed.
	rec = env.do(http.MethodPost, "/api/v1/sync", syncBody("install-1", "mbp", "darwin", "arm64", "0.8.0"), bearer(plain))
	if rec.Code != http.StatusOK {
		t.Fatalf("sync status = %d", rec.Code)
	}
	env.clock = env.clock.Add(2 * time.Hour)
	if _, err := env.store.MarkTimedOutRuns(context.Background(), env.clock.Add(-time.Hour).Format(time.RFC3339Nano)); err != nil {
		t.Fatalf("mark timeout: %v", err)
	}
	rec = env.adminDo(http.MethodGet, "/api/admin/machines", nil, cookies, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &machines)
	m = machines.Machines[0]
	if m.LastSync == nil || m.LastSync.Status != "failed" || m.LastSync.FailureReason == "" {
		t.Fatalf("timeout run mapping = %+v", m.LastSync)
	}

	// Overview aggregates machines, drift, failures and syncs with mapped statuses.
	rec = env.adminDo(http.MethodGet, "/api/admin/overview", nil, cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("overview status = %d body=%s", rec.Code, rec.Body.String())
	}
	var overview overviewResp
	if err := json.Unmarshal(rec.Body.Bytes(), &overview); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if overview.MachineCount != 1 || overview.OnlineMachineCount != 1 {
		t.Fatalf("overview counts = %d/%d", overview.MachineCount, overview.OnlineMachineCount)
	}
	for _, run := range overview.RecentSyncs {
		if run.Status != "ok" && run.Status != "failed" && run.Status != "partial" && run.Status != "blocked" && run.Status != "running" {
			t.Fatalf("overview run status not frontend-aligned: %q", run.Status)
		}
	}
	if len(overview.RecentSyncs) == 0 || len(overview.RecentFailures) == 0 {
		t.Fatalf("overview runs=%+v failures=%+v", overview.RecentSyncs, overview.RecentFailures)
	}
	if len(overview.DriftedTools) != 1 || overview.DriftedTools[0].ID != "codex" {
		t.Fatalf("overview drift = %+v", overview.DriftedTools)
	}

	env.clock = env.clock.Add(25 * time.Hour)
	cookies, _ = env.login()
	rec = env.adminDo(http.MethodGet, "/api/admin/overview", nil, cookies, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &overview)
	if overview.OnlineMachineCount != 0 {
		t.Fatalf("stale machine still counted online: %d", overview.OnlineMachineCount)
	}
}

func TestAdminCheckToolEndpoint(t *testing.T) {
	env := newTestEnv(t)
	env.seedTool("codex", store.ToolTargets{Mode: "all"}, []store.AssetInput{
		releaseAsset("darwin", "arm64", "codex.tar.gz"),
	}, "0.177.0")
	env.fetcher.setGitHubFixture()
	// Wire a checker into the server.
	env.server.checker = newTestChecker(env)
	cookies, csrf := env.login()

	rec := env.adminDo(http.MethodPost, "/api/admin/tools/codex/check", nil, cookies, csrf)
	if rec.Code != http.StatusOK {
		t.Fatalf("check status = %d body=%s", rec.Code, rec.Body.String())
	}
	var detail toolDetailResp
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode check detail: %v", err)
	}
	if detail.LatestVersion != "0.177.4" || detail.DesiredVersion != "0.177.4" {
		t.Fatalf("after check = %+v", detail.toolSummaryResp)
	}
	rec = env.adminDo(http.MethodPost, "/api/admin/tools/missing/check", nil, cookies, csrf)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("check missing status = %d, want 404", rec.Code)
	}
}

func hasAudit(events []store.AuditEvent, action string) bool {
	for _, ev := range events {
		if ev.Action == action {
			return true
		}
	}
	return false
}

func jsonContains(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}
