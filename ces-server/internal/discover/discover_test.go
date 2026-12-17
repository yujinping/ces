package discover

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

type fakeGetResponse struct {
	status int
	body   string
	err    error
}

type fakeStreamResponse struct {
	status int
	body   string
	header http.Header
	err    error
}

type fakeFetcher struct {
	gets    map[string]fakeGetResponse
	streams map[string]fakeStreamResponse
}

func (f *fakeFetcher) Get(_ context.Context, rawURL string, _ int64) (*Response, error) {
	resp, ok := f.gets[rawURL]
	if !ok {
		return nil, fmt.Errorf("fake fetcher: unexpected GET %s", rawURL)
	}
	if resp.err != nil {
		return nil, resp.err
	}
	status := resp.status
	if status == 0 {
		status = http.StatusOK
	}
	return &Response{FinalURL: rawURL, Status: status, Header: http.Header{}, Body: []byte(resp.body)}, nil
}

func (f *fakeFetcher) Stream(_ context.Context, rawURL string, _ int64) (*StreamResponse, error) {
	resp, ok := f.streams[rawURL]
	if !ok {
		return nil, fmt.Errorf("fake fetcher: unexpected STREAM %s", rawURL)
	}
	if resp.err != nil {
		return nil, resp.err
	}
	status := resp.status
	if status == 0 {
		status = http.StatusOK
	}
	header := resp.header
	if header == nil {
		header = http.Header{}
	}
	return &StreamResponse{FinalURL: rawURL, Status: status, Header: header, Body: io.NopCloser(strings.NewReader(resp.body))}, nil
}

const (
	shaA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	shaB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	shaC = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
)

type githubTestAsset struct {
	name string
	sha  string
}

func githubReleasesHTML(tags ...string) string {
	var b strings.Builder
	for _, tag := range tags {
		fmt.Fprintf(&b, `<a href="/openai/codex/releases/tag/%s">%s</a>`, tag, tag)
	}
	return b.String()
}

func githubAssetsHTML(tag string, assets ...githubTestAsset) string {
	var b strings.Builder
	for _, asset := range assets {
		fmt.Fprintf(&b, `<a href="/openai/codex/releases/download/%s/%s"><span class="text-bold">%s</span></a>`, tag, asset.name, asset.name)
		if asset.sha != "" {
			fmt.Fprintf(&b, `<clipboard-copy aria-label="Copy to clipboard digest for %s" value="sha256:%s"></clipboard-copy>`, asset.name, asset.sha)
		}
	}
	return b.String()
}

func newTestDiscoverer(f *fakeFetcher) *Discoverer {
	return New(Options{Fetcher: f})
}

const githubReleasesURL = "https://github.com/openai/codex/releases"

func TestDiscoverGitHubRepo(t *testing.T) {
	f := &fakeFetcher{gets: map[string]fakeGetResponse{
		githubReleasesURL: {body: githubReleasesHTML("rust-v0.177.4", "rust-v0.177.0", "rust-v0.178.0-beta.1")},
		"https://github.com/openai/codex/releases/expanded_assets/rust-v0.177.4": {body: githubAssetsHTML("rust-v0.177.4",
			githubTestAsset{"codex-aarch64-apple-darwin.tar.gz", shaA},
			githubTestAsset{"codex-x86_64-unknown-linux-musl.tar.gz", shaB},
			githubTestAsset{"codex-app-server-aarch64-apple-darwin.tar.gz", shaC},
		)},
	}}
	d := newTestDiscoverer(f)
	draft, err := d.Discover(context.Background(), "https://github.com/openai/codex")
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if draft.Driver != "release" || draft.Source != "openai/codex" || draft.Command != "codex" {
		t.Fatalf("unexpected draft header: %+v", draft)
	}
	if draft.LatestVersion != "0.177.4" {
		t.Fatalf("latest_version = %q, want 0.177.4", draft.LatestVersion)
	}
	if draft.TagTemplate != "rust-v$VERSION" {
		t.Fatalf("tag_template = %q, want rust-v$VERSION", draft.TagTemplate)
	}
	if draft.AssetTemplate != "codex-$TRIPLE.tar.gz" {
		t.Fatalf("asset_template = %q", draft.AssetTemplate)
	}
	if draft.ChecksumSource != ChecksumGitHubDigest {
		t.Fatalf("checksum_source = %q", draft.ChecksumSource)
	}
	if draft.AssetAmbiguous {
		t.Fatal("asset_ambiguous should be false")
	}
	if len(draft.Assets) != 3 {
		t.Fatalf("assets = %+v, want all 3 candidates", draft.Assets)
	}
	byPlatform := map[string]DraftAsset{}
	for _, a := range draft.Assets {
		if a.Selected {
			if _, exists := byPlatform[a.Platform]; exists {
				t.Fatalf("platform %s has more than one selected asset", a.Platform)
			}
			byPlatform[a.Platform] = a
		}
	}
	if byPlatform["darwin/arm64"].Filename != "codex-aarch64-apple-darwin.tar.gz" {
		t.Fatalf("darwin/arm64 asset = %+v", byPlatform["darwin/arm64"])
	}
	if byPlatform["darwin/arm64"].SHA256 != shaA {
		t.Fatalf("darwin/arm64 sha = %q", byPlatform["darwin/arm64"].SHA256)
	}
	if byPlatform["linux/amd64"].SHA256 != shaB {
		t.Fatalf("linux/amd64 sha = %q", byPlatform["linux/amd64"].SHA256)
	}
	if draft.Warnings == nil {
		t.Fatal("warnings must be a non-nil slice")
	}
}

func TestDiscoverGitHubPrereleaseNotChosen(t *testing.T) {
	f := &fakeFetcher{gets: map[string]fakeGetResponse{
		githubReleasesURL: {body: githubReleasesHTML("rust-v0.177.4", "rust-v0.178.0-beta.1")},
		"https://github.com/openai/codex/releases/expanded_assets/rust-v0.177.4": {body: githubAssetsHTML("rust-v0.177.4", githubTestAsset{"codex-aarch64-apple-darwin.tar.gz", shaA})},
	}}
	draft, err := newTestDiscoverer(f).Discover(context.Background(), "https://github.com/openai/codex/releases")
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if draft.LatestVersion == "0.178.0-beta.1" {
		t.Fatal("stable channel must not pick a prerelease")
	}
}

func TestDiscoverGitHubChecksumFile(t *testing.T) {
	f := &fakeFetcher{gets: map[string]fakeGetResponse{
		githubReleasesURL: {body: githubReleasesHTML("rust-v0.177.4")},
		"https://github.com/openai/codex/releases/expanded_assets/rust-v0.177.4": {body: githubAssetsHTML("rust-v0.177.4",
			githubTestAsset{"codex-aarch64-apple-darwin.tar.gz", ""},
			githubTestAsset{"SHA256SUMS", ""},
		)},
		"https://github.com/openai/codex/releases/download/rust-v0.177.4/SHA256SUMS": {body: shaA + "  codex-aarch64-apple-darwin.tar.gz\n"},
	}}
	draft, err := newTestDiscoverer(f).Discover(context.Background(), "https://github.com/openai/codex")
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if draft.ChecksumSource != ChecksumFile {
		t.Fatalf("checksum_source = %q, want %q", draft.ChecksumSource, ChecksumFile)
	}
	if len(draft.Assets) != 1 || draft.Assets[0].SHA256 != shaA {
		t.Fatalf("assets = %+v", draft.Assets)
	}
}

func TestDiscoverGitHubMissingChecksumWarns(t *testing.T) {
	f := &fakeFetcher{gets: map[string]fakeGetResponse{
		githubReleasesURL: {body: githubReleasesHTML("rust-v0.177.4")},
		"https://github.com/openai/codex/releases/expanded_assets/rust-v0.177.4": {body: githubAssetsHTML("rust-v0.177.4", githubTestAsset{"codex-aarch64-apple-darwin.tar.gz", ""})},
	}}
	draft, err := newTestDiscoverer(f).Discover(context.Background(), "https://github.com/openai/codex")
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if draft.ChecksumSource != ChecksumNone {
		t.Fatalf("checksum_source = %q, want none", draft.ChecksumSource)
	}
	if len(draft.Assets) != 1 || draft.Assets[0].SHA256 != "" {
		t.Fatalf("assets = %+v", draft.Assets)
	}
	joined := strings.Join(draft.Warnings, "\n")
	if !strings.Contains(joined, "missing sha256") {
		t.Fatalf("warnings missing sha256 notice: %v", draft.Warnings)
	}
}

func TestDiscoverGitHubAmbiguousAssets(t *testing.T) {
	f := &fakeFetcher{gets: map[string]fakeGetResponse{
		githubReleasesURL: {body: githubReleasesHTML("rust-v0.177.4")},
		"https://github.com/openai/codex/releases/expanded_assets/rust-v0.177.4": {body: githubAssetsHTML("rust-v0.177.4",
			githubTestAsset{"codex-aarch64-apple-darwin.tar.gz", shaA},
			githubTestAsset{"codex-arm64-darwin.tar.gz", shaB},
		)},
	}}
	draft, err := newTestDiscoverer(f).Discover(context.Background(), "https://github.com/openai/codex")
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if !draft.AssetAmbiguous {
		t.Fatal("expected asset_ambiguous=true")
	}
	if len(draft.Assets) != 2 {
		t.Fatalf("expected both candidates, got %+v", draft.Assets)
	}
	selected := 0
	for _, a := range draft.Assets {
		if !a.NeedsChoice {
			t.Fatalf("tied platform candidate must be marked needs_choice: %+v", a)
		}
		if a.Selected {
			selected++
			if a.Filename != "codex-aarch64-apple-darwin.tar.gz" {
				t.Fatalf("tie should deterministically select the first candidate: %+v", a)
			}
		}
	}
	if selected != 1 {
		t.Fatalf("tie must select exactly one candidate, got %d", selected)
	}
	if !strings.Contains(strings.Join(draft.Warnings, "\n"), "multiple asset candidates") {
		t.Fatalf("warnings: %v", draft.Warnings)
	}
}

func TestDiscoverGitHubAutoSelectsPrimaryAssetAmongHelpers(t *testing.T) {
	f := &fakeFetcher{gets: map[string]fakeGetResponse{
		githubReleasesURL: {body: githubReleasesHTML("rust-v0.177.4")},
		"https://github.com/openai/codex/releases/expanded_assets/rust-v0.177.4": {body: githubAssetsHTML("rust-v0.177.4",
			githubTestAsset{"codex-app-server-aarch64-apple-darwin.tar.gz", shaA},
			githubTestAsset{"codex-code-mode-host-aarch64-apple-darwin.tar.gz", shaB},
			githubTestAsset{"codex-responses-api-proxy-aarch64-apple-darwin.tar.gz", shaC},
			githubTestAsset{"codex-aarch64-apple-darwin.tar.gz", shaA},
		)},
	}}
	draft, err := newTestDiscoverer(f).Discover(context.Background(), "https://github.com/openai/codex")
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if draft.AssetAmbiguous {
		t.Fatal("helper assets must not tie with the primary command asset")
	}
	var selected []DraftAsset
	for _, asset := range draft.Assets {
		if asset.Platform == "darwin/arm64" && asset.Selected {
			selected = append(selected, asset)
		}
	}
	if len(selected) != 1 || selected[0].Filename != "codex-aarch64-apple-darwin.tar.gz" {
		t.Fatalf("selected = %+v, want primary codex asset", selected)
	}
	for _, asset := range draft.Assets {
		if asset.NeedsChoice {
			t.Fatalf("unique primary asset must not need a choice: %+v", asset)
		}
	}
}

func TestDiscoverGitHubPrefersWindowsZipAndSkipsUnsupportedAssets(t *testing.T) {
	f := &fakeFetcher{gets: map[string]fakeGetResponse{
		githubReleasesURL: {body: githubReleasesHTML("rust-v0.177.4")},
		"https://github.com/openai/codex/releases/expanded_assets/rust-v0.177.4": {body: githubAssetsHTML("rust-v0.177.4",
			githubTestAsset{"codex-x86_64-pc-windows-msvc.exe", shaA},
			githubTestAsset{"codex-x86_64-pc-windows-msvc.exe.zip", shaB},
			githubTestAsset{"codex-x86_64-pc-windows-msvc.tar.zst", shaC},
			githubTestAsset{"codex-x86_64-pc-windows-msvc.pkg", shaC},
		)},
	}}
	draft, err := newTestDiscoverer(f).Discover(context.Background(), "https://github.com/openai/codex")
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if len(draft.Assets) != 2 {
		t.Fatalf("assets = %+v, want only supported candidates", draft.Assets)
	}
	selected := ""
	for _, asset := range draft.Assets {
		if asset.Platform == "windows/amd64" && asset.Selected {
			selected = asset.Filename
		}
	}
	if selected != "codex-x86_64-pc-windows-msvc.exe.zip" {
		t.Fatalf("selected = %q, want windows zip", selected)
	}
}

func TestDiscoverNPM(t *testing.T) {
	endpoint := "https://registry.npmjs.org/@scope%2Ftool"
	body := `{"name":"@scope/tool","dist-tags":{"latest":"1.2.3"},"versions":{"1.2.3":{"version":"1.2.3","bin":{"tool":"bin/tool.js"}}}}`
	f := &fakeFetcher{gets: map[string]fakeGetResponse{endpoint: {body: body}}}
	draft, err := newTestDiscoverer(f).Discover(context.Background(), "https://www.npmjs.com/package/@scope/tool")
	if err != nil {
		t.Fatalf("discover npm: %v", err)
	}
	if draft.Driver != "npm" || draft.Source != "@scope/tool" || draft.LatestVersion != "1.2.3" || draft.Command != "tool" {
		t.Fatalf("unexpected npm draft: %+v", draft)
	}
	if draft.ChecksumSource != ChecksumNPM {
		t.Fatalf("checksum_source = %q", draft.ChecksumSource)
	}
}

func TestDiscoverBrew(t *testing.T) {
	endpoint := "https://formulae.brew.sh/api/formula/ripgrep.json"
	body := `{"name":"ripgrep","versions":{"stable":"14.1.0"},"bin":["bin/rg"]}`
	f := &fakeFetcher{gets: map[string]fakeGetResponse{endpoint: {body: body}}}
	draft, err := newTestDiscoverer(f).Discover(context.Background(), "https://formulae.brew.sh/formula/ripgrep")
	if err != nil {
		t.Fatalf("discover brew: %v", err)
	}
	if draft.Driver != "brew" || draft.Source != "ripgrep" || draft.LatestVersion != "14.1.0" || draft.Command != "rg" {
		t.Fatalf("unexpected brew draft: %+v", draft)
	}
}

func TestDiscoverDirectURL(t *testing.T) {
	target := "https://downloads.example.com/tool-1.2.3-linux-amd64.tar.gz"
	f := &fakeFetcher{streams: map[string]fakeStreamResponse{
		target: {body: "hello world", header: http.Header{"Content-Length": []string{"11"}}},
	}}
	draft, err := newTestDiscoverer(f).Discover(context.Background(), target)
	if err != nil {
		t.Fatalf("discover direct: %v", err)
	}
	if draft.Driver != "release" || draft.LatestVersion != "1.2.3" {
		t.Fatalf("unexpected direct draft: %+v", draft)
	}
	if draft.ChecksumSource != ChecksumComputed {
		t.Fatalf("checksum_source = %q", draft.ChecksumSource)
	}
	if len(draft.Assets) != 1 {
		t.Fatalf("assets = %+v", draft.Assets)
	}
	a := draft.Assets[0]
	sum := sha256.Sum256([]byte("hello world"))
	if a.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("sha = %q", a.SHA256)
	}
	if a.Platform != "linux/amd64" || !a.Selected {
		t.Fatalf("asset = %+v", a)
	}
	if len(draft.Warnings) == 0 {
		t.Fatal("direct URL should warn admin to confirm command/install method")
	}
}

func TestDiscoverInvalidURL(t *testing.T) {
	d := newTestDiscoverer(&fakeFetcher{})
	for _, raw := range []string{"", "ftp://example.com/x", "not a url", "https://github.com/onlyowner"} {
		if _, err := d.Discover(context.Background(), raw); err == nil {
			t.Fatalf("expected error for %q", raw)
		}
	}
}

func TestDiscoverRejectsGitHubAPIWithoutFetching(t *testing.T) {
	d := newTestDiscoverer(&fakeFetcher{})
	_, err := d.Discover(context.Background(), "https://api.github.com/repos/openai/codex")
	if !errors.Is(err, ErrInvalidURL) {
		t.Fatalf("Discover(api.github.com) error = %v, want ErrInvalidURL", err)
	}
}

func TestCheckGitHubAndDirect(t *testing.T) {
	f := &fakeFetcher{gets: map[string]fakeGetResponse{
		githubReleasesURL: {body: githubReleasesHTML("rust-v0.177.4")},
		"https://github.com/openai/codex/releases/expanded_assets/rust-v0.177.4": {body: githubAssetsHTML("rust-v0.177.4",
			githubTestAsset{"codex-aarch64-apple-darwin.tar.gz", shaA},
			githubTestAsset{"codex-x86_64-unknown-linux-musl.tar.gz", shaB},
		)},
	}}
	d := newTestDiscoverer(f)
	rel, _, err := d.Check(context.Background(), catalogSourceGitHub(), installRelease(), "stable")
	if err != nil {
		t.Fatalf("check github: %v", err)
	}
	if rel.Version != "0.177.4" || len(rel.Assets) != 2 || rel.BlockReason != "" {
		t.Fatalf("unexpected release: %+v", rel)
	}
	if _, _, err := d.Check(context.Background(), catalogSourceDirect(), installRelease(), "stable"); !errors.Is(err, ErrNoUpstream) {
		t.Fatalf("direct check err = %v, want ErrNoUpstream", err)
	}
}

func TestCheckGitHubUsesAssetPreferences(t *testing.T) {
	f := &fakeFetcher{gets: map[string]fakeGetResponse{
		githubReleasesURL: {body: githubReleasesHTML("rust-v0.177.4")},
		"https://github.com/openai/codex/releases/expanded_assets/rust-v0.177.4": {body: githubAssetsHTML("rust-v0.177.4",
			githubTestAsset{"codex-aarch64-apple-darwin.tar.gz", shaA},
			githubTestAsset{"codex-app-server-aarch64-apple-darwin.tar.gz", shaB},
		)},
	}}
	install := installRelease()
	install.AssetPreferences = map[string]string{
		"darwin/arm64": "codex-app-server-$TRIPLE.tar.gz",
	}
	rel, _, err := newTestDiscoverer(f).Check(context.Background(), catalogSourceGitHub(), install, "stable")
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if len(rel.Assets) != 1 || rel.Assets[0].Filename != "codex-app-server-aarch64-apple-darwin.tar.gz" {
		t.Fatalf("assets = %+v, want preferred asset", rel.Assets)
	}
	if len(rel.Candidates) != 2 {
		t.Fatalf("candidates = %+v, want both", rel.Candidates)
	}
}

func TestCheckGitHubPreferenceClearsTieNeedsChoice(t *testing.T) {
	f := &fakeFetcher{gets: map[string]fakeGetResponse{
		githubReleasesURL: {body: githubReleasesHTML("rust-v0.177.4")},
		"https://github.com/openai/codex/releases/expanded_assets/rust-v0.177.4": {body: githubAssetsHTML("rust-v0.177.4",
			githubTestAsset{"codex-alpha-aarch64-apple-darwin.tar.gz", shaA},
			githubTestAsset{"codex-beta-aarch64-apple-darwin.tar.gz", shaB},
		)},
	}}
	install := installRelease()
	install.AssetPreferences = map[string]string{
		"darwin/arm64": "codex-beta-$TRIPLE.tar.gz",
	}
	rel, warnings, err := newTestDiscoverer(f).Check(context.Background(), catalogSourceGitHub(), install, "stable")
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if rel.BlockReason != "" || len(rel.Assets) != 1 || rel.Assets[0].Filename != "codex-beta-aarch64-apple-darwin.tar.gz" {
		t.Fatalf("release = %+v", rel)
	}
	for _, candidate := range rel.Candidates {
		if candidate.NeedsChoice {
			t.Fatalf("matched preference must clear needs_choice: %+v", candidate)
		}
	}
	if len(warnings) != 0 {
		t.Fatalf("matched preference should not warn: %v", warnings)
	}
}

func TestCheckGitHubTieDoesNotBlock(t *testing.T) {
	f := &fakeFetcher{gets: map[string]fakeGetResponse{
		githubReleasesURL: {body: githubReleasesHTML("rust-v0.177.4")},
		"https://github.com/openai/codex/releases/expanded_assets/rust-v0.177.4": {body: githubAssetsHTML("rust-v0.177.4",
			githubTestAsset{"codex-aarch64-apple-darwin.tar.gz", shaA},
			githubTestAsset{"codex-arm64-darwin.tar.gz", shaB},
		)},
	}}
	rel, warnings, err := newTestDiscoverer(f).Check(context.Background(), catalogSourceGitHub(), installRelease(), "stable")
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if rel.BlockReason != "" {
		t.Fatalf("tie must not block, reason = %q", rel.BlockReason)
	}
	if len(rel.Assets) != 1 || len(rel.Candidates) != 2 {
		t.Fatalf("release = %+v", rel)
	}
	if !strings.Contains(strings.Join(warnings, "\n"), "multiple asset candidates") {
		t.Fatalf("warnings = %v", warnings)
	}
}

func testHTTPFetcher(t *testing.T, handler http.Handler, extra map[string][]net.IP) (*HTTPFetcher, *http.Server) {
	t.Helper()
	srv := &http.Server{Handler: handler}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	f := NewHTTPFetcher()
	ips := map[string][]net.IP{"public.test": {net.ParseIP("93.184.216.34")}}
	for k, v := range extra {
		ips[k] = v
	}
	f.Resolver = stubResolver(ips)
	f.dialHook = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", ln.Addr().String())
	}
	return f, srv
}

type stubResolver map[string][]net.IP

func (s stubResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	ips, ok := s[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	out := make([]net.IPAddr, 0, len(ips))
	for _, ip := range ips {
		out = append(out, net.IPAddr{IP: ip})
	}
	return out, nil
}

func TestIsBlockedAddr(t *testing.T) {
	blocked := []string{"127.0.0.1", "::1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.169.254", "224.0.0.1", "0.0.0.0", "100.64.0.1", "fd00::1", "fd00:ec2::254", "::ffff:127.0.0.1"}
	for _, raw := range blocked {
		addr := parseAddr(t, raw)
		if !IsBlockedAddr(addr) {
			t.Fatalf("expected %s to be blocked", raw)
		}
	}
	for _, raw := range []string{"93.184.216.34", "8.8.8.8", "2606:4700:4700::1111"} {
		addr := parseAddr(t, raw)
		if IsBlockedAddr(addr) {
			t.Fatalf("expected %s to be allowed", raw)
		}
	}
}

func TestValidateURLBlocksPrivateAndMetadata(t *testing.T) {
	f := NewHTTPFetcher()
	f.Resolver = stubResolver{
		"internal.test": {net.ParseIP("10.1.2.3")},
		"mixed.test":    {net.ParseIP("93.184.216.34"), net.ParseIP("192.168.1.4")},
		"public.test":   {net.ParseIP("93.184.216.34")},
	}
	cases := []struct {
		url  string
		want error
	}{
		{"http://127.0.0.1/", ErrBlockedURL},
		{"http://[::1]/", ErrBlockedURL},
		{"http://169.254.169.254/latest/meta-data/", ErrBlockedURL},
		{"http://localhost/", ErrBlockedURL},
		{"http://internal.test/", ErrBlockedURL},
		{"http://mixed.test/", ErrBlockedURL},
		{"http://does-not-resolve.test/", ErrBlockedURL},
		{"ftp://public.test/x", ErrInvalidURL},
		{"https://user:pass@public.test/", ErrInvalidURL},
	}
	for _, tc := range cases {
		if _, err := f.validateURL(context.Background(), tc.url); !errors.Is(err, tc.want) {
			t.Fatalf("validateURL(%q) err = %v, want %v", tc.url, err, tc.want)
		}
	}
	if _, err := f.validateURL(context.Background(), "https://public.test/x"); err != nil {
		t.Fatalf("public url rejected: %v", err)
	}
}

func TestHTTPFetcherBlocksLoopbackBeforeDial(t *testing.T) {
	f := NewHTTPFetcher()
	_, err := f.Get(context.Background(), "http://127.0.0.1:9/", 1024)
	if !errors.Is(err, ErrBlockedURL) {
		t.Fatalf("err = %v, want ErrBlockedURL", err)
	}
}

func TestHTTPFetcherRedirectToMetadataBlocked(t *testing.T) {
	f, _ := testHTTPFetcher(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}), nil)
	_, err := f.Get(context.Background(), "http://public.test/start", 1024)
	if !errors.Is(err, ErrBlockedURL) {
		t.Fatalf("err = %v, want ErrBlockedURL", err)
	}
}

func TestHTTPFetcherRedirectToPrivateHostBlocked(t *testing.T) {
	f, _ := testHTTPFetcher(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://internal.test/", http.StatusFound)
	}), map[string][]net.IP{"internal.test": {net.ParseIP("10.0.0.5")}})
	_, err := f.Get(context.Background(), "http://public.test/start", 1024)
	if !errors.Is(err, ErrBlockedURL) {
		t.Fatalf("err = %v, want ErrBlockedURL", err)
	}
}

func TestHTTPFetcherRedirectLimit(t *testing.T) {
	f, _ := testHTTPFetcher(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://public.test/loop", http.StatusFound)
	}), nil)
	f.MaxRedirects = 2
	_, err := f.Get(context.Background(), "http://public.test/start", 1024)
	if !errors.Is(err, ErrTooManyRedirects) {
		t.Fatalf("err = %v, want ErrTooManyRedirects", err)
	}
}

func TestHTTPFetcherHTTPSDowngradeBlocked(t *testing.T) {
	f := NewHTTPFetcher()
	f.Resolver = stubResolver{"public.test": {net.ParseIP("93.184.216.34")}}
	prev, _ := http.NewRequest(http.MethodGet, "https://public.test/", nil)
	next, _ := http.NewRequest(http.MethodGet, "http://public.test/", nil)
	if err := f.checkRedirect(next, []*http.Request{prev}); !errors.Is(err, ErrBlockedURL) {
		t.Fatalf("err = %v, want ErrBlockedURL", err)
	}
}

func TestHTTPFetcherTimeoutAndSizeLimit(t *testing.T) {
	f, _ := testHTTPFetcher(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			time.Sleep(200 * time.Millisecond)
			_, _ = w.Write([]byte("late"))
			return
		}
		flusher, _ := w.(http.Flusher)
		w.WriteHeader(http.StatusOK)
		for i := 0; i < 20; i++ {
			_, _ = w.Write([]byte(strings.Repeat("a", 200)))
			if flusher != nil {
				flusher.Flush()
			}
		}
	}), nil)
	f.Timeout = 60 * time.Millisecond
	_, err := f.Get(context.Background(), "http://public.test/slow", 1024)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout err = %v, want DeadlineExceeded", err)
	}
	f.Timeout = time.Second
	_, err = f.Get(context.Background(), "http://public.test/big", 100)
	if !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("size err = %v, want ErrResponseTooLarge", err)
	}
}
