package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/yujinping/ces/ces-server/internal/auth"
	"github.com/yujinping/ces/ces-server/internal/catalog"
	"github.com/yujinping/ces/ces-server/internal/checker"
	"github.com/yujinping/ces/ces-server/internal/discover"
	"github.com/yujinping/ces/ces-server/internal/store"
	"github.com/yujinping/ces/internal/protocol"
)

const testSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

type fakeFetcher struct {
	response  *discover.Response
	responses map[string]*discover.Response
	err       error
}

func (f *fakeFetcher) Get(_ context.Context, rawURL string, _ int64) (*discover.Response, error) {
	if f.err != nil {
		return nil, f.err
	}
	if response := f.responses[rawURL]; response != nil {
		return response, nil
	}
	if f.response == nil {
		return &discover.Response{FinalURL: rawURL, Status: http.StatusNotFound}, nil
	}
	return f.response, nil
}

func (f *fakeFetcher) setGitHubFixture() {
	f.responses = map[string]*discover.Response{
		"https://github.com/openai/codex/releases":                               {FinalURL: "https://github.com/openai/codex/releases", Status: http.StatusOK, Body: []byte(githubReleasesFixture())},
		"https://github.com/openai/codex/releases/expanded_assets/rust-v0.177.4": {FinalURL: "https://github.com/openai/codex/releases/expanded_assets/rust-v0.177.4", Status: http.StatusOK, Body: []byte(githubAssetsFixture())},
	}
}

func (f *fakeFetcher) Stream(_ context.Context, rawURL string, _ int64) (*discover.StreamResponse, error) {
	return nil, fmt.Errorf("stream not supported")
}

type testEnv struct {
	t       *testing.T
	store   *store.Store
	server  *Server
	handler http.Handler
	clock   time.Time
	fetcher *fakeFetcher
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "ces.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	env := &testEnv{t: t, store: st, clock: time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC), fetcher: &fakeFetcher{}}
	nowFn := func() time.Time { return env.clock }
	st.SetClock(nowFn)
	if _, err := st.SetAdminTokenHash(context.Background(), auth.HashToken("admin-secret"), false); err != nil {
		t.Fatalf("set admin token: %v", err)
	}
	env.server = New(Dependencies{
		Store:      st,
		Discoverer: discover.New(discover.Options{Fetcher: env.fetcher}),
		Now:        nowFn,
	}, Config{SessionTTL: 12 * time.Hour})
	env.handler = env.server.Handler()
	return env
}

func (e *testEnv) do(method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	var payload []byte
	if body != nil {
		switch v := body.(type) {
		case string:
			payload = []byte(v)
		default:
			raw, err := json.Marshal(body)
			if err != nil {
				e.t.Fatalf("marshal body: %v", err)
			}
			payload = raw
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(payload))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

func decodeMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
	return out
}

func (e *testEnv) login() (cookies []*http.Cookie, csrf string) {
	e.t.Helper()
	rec := e.do(http.MethodPost, "/api/admin/login", map[string]string{"token": "admin-secret"}, nil)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("login status = %d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeMap(e.t, rec)
	csrf, _ = body["csrf_token"].(string)
	if csrf == "" {
		e.t.Fatalf("login response missing csrf_token: %s", rec.Body.String())
	}
	return rec.Result().Cookies(), csrf
}

func (e *testEnv) adminDo(method, path string, body any, cookies []*http.Cookie, csrf string) *httptest.ResponseRecorder {
	e.t.Helper()
	headers := map[string]string{}
	if csrf != "" {
		headers["X-CSRF-Token"] = csrf
	}
	var payload []byte
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			e.t.Fatalf("marshal body: %v", err)
		}
		payload = raw
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(payload))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) createDeviceToken(name, group string) (id, plain string) {
	e.t.Helper()
	plain, hash, prefix := auth.NewDeviceToken()
	tok, err := e.store.CreateDeviceToken(context.Background(), store.DeviceTokenInput{
		ID: store.NewDeviceTokenID(), Hash: hash, Prefix: prefix, Name: name, Group: group,
	}, "test")
	if err != nil {
		e.t.Fatalf("create device token: %v", err)
	}
	return tok.ID, plain
}

func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

func (e *testEnv) seedTool(name string, targets store.ToolTargets, assets []store.AssetInput, version string) store.Tool {
	e.t.Helper()
	tool, err := e.store.CreateTool(context.Background(), store.CreateToolInput{
		Kind:       catalog.KindTool,
		Name:       name,
		Driver:     "release",
		Source:     catalog.Source{Type: "github_release", URL: "https://github.com/openai/" + name, Repo: "openai/" + name},
		Install:    catalog.InstallDesc{Driver: "release", Command: name, Dir: "/usr/local/bin", Checksum: "GitHub release page sha256 digest"},
		Track:      catalog.TrackLatest,
		Enabled:    true,
		Targets:    targets,
		Version:    store.ToolVersionInput{Version: version, UpstreamTag: "v" + version, Assets: assets},
		SetDesired: true,
	}, "test")
	if err != nil {
		e.t.Fatalf("seed tool %s: %v", name, err)
	}
	return tool
}

func releaseAsset(osName, arch, filename string) store.AssetInput {
	return store.AssetInput{OS: osName, Arch: arch, URL: "https://example.com/" + filename, Filename: filename, SHA256: testSHA, Size: 10, Format: "tar.gz"}
}

func syncBody(installID, name, osName, arch, clientVersion string) map[string]any {
	return map[string]any{
		"api_version": protocolVersion,
		"machine": map[string]any{
			"install_id": installID, "name": name, "hostname": name + ".local",
			"os": osName, "arch": arch, "client_version": clientVersion,
		},
		"inventory": []any{},
	}
}

func newTestChecker(env *testEnv) *checker.Checker {
	return &checker.Checker{
		Store:    env.store,
		Upstream: discover.New(discover.Options{Fetcher: env.fetcher}),
		Actor:    "admin",
	}
}

const protocolVersion = protocol.APIVersion
