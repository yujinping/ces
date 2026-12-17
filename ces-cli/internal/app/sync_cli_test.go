package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yujinping/ces/ces-cli/internal/config"
	"github.com/yujinping/ces/ces-cli/internal/localstate"
	"github.com/yujinping/ces/ces-cli/internal/syncagent"
)

type syncServer struct {
	syncHits    int32
	reportHits  int32
	syncStatus  int32
	syncBody    string
	reportBody  string
	reportCode  int
	lastReport  string
	lastSyncReq string
}

func newSyncServer(t *testing.T, s *syncServer) *httptest.Server {
	t.Helper()
	s.syncStatus = 200
	s.reportCode = 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/sync":
			atomic.AddInt32(&s.syncHits, 1)
			buf := make([]byte, 8192)
			n, _ := r.Body.Read(buf)
			s.lastSyncReq = string(buf[:n])
			w.Header().Set("Content-Type", "application/json")
			if s.syncStatus != 200 {
				w.WriteHeader(int(s.syncStatus))
			}
			_, _ = w.Write([]byte(s.syncBody))
		case "/api/v1/sync/report":
			atomic.AddInt32(&s.reportHits, 1)
			buf := make([]byte, 16384)
			n, _ := r.Body.Read(buf)
			s.lastReport = string(buf[:n])
			if s.reportCode != 200 {
				w.WriteHeader(s.reportCode)
			}
			_, _ = w.Write([]byte(s.reportBody))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (s *syncServer) resetBodies() {
	s.syncBody = `{"api_version":1,"state_id":"st_1","tools":[]}`
	s.reportBody = `{}`
}

func setupSyncEnv(t *testing.T, srvURL, token string) testDeps {
	t.Helper()
	td := newTestDeps(t)
	td.deps.LookupEnv = func(key string) (string, bool) {
		switch key {
		case "HOME":
			return td.home, true
		case "CES_STATE":
			return filepath.Join(td.home, "state"), true
		case "CES_CACHE":
			return filepath.Join(td.home, "cache"), true
		}
		return "", false
	}
	cfgPath := filepath.Join(td.home, ".config", "ces", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := config.WriteNew(cfgPath, config.Config{Server: config.ServerConfig{URL: srvURL, Token: token}}, true); err != nil {
		t.Fatal(err)
	}
	return td
}

func TestSyncSuccessExit0AndReports(t *testing.T) {
	s := &syncServer{}
	srv := newSyncServer(t, s)
	s.resetBodies()
	td := setupSyncEnv(t, srv.URL, "tok-secret")

	if code := td.run("sync"); code != 0 {
		t.Fatalf("sync exit = %d, stderr=%q", code, td.stderr.String())
	}
	if atomic.LoadInt32(&s.syncHits) != 1 {
		t.Fatalf("sync hits = %d", s.syncHits)
	}
	if atomic.LoadInt32(&s.reportHits) != 0 {
		t.Fatalf("empty latest state should not report; hits=%d", s.reportHits)
	}
	if strings.Contains(td.stdout.String()+td.stderr.String(), "tok-secret") {
		t.Fatal("output leaked token")
	}
	stateDir := filepath.Join(td.home, "state")
	if _, err := os.Stat(filepath.Join(stateDir, "install_id")); err != nil {
		t.Fatalf("install id missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "summary.json")); err != nil {
		t.Fatalf("summary missing: %v", err)
	}
}

func TestSyncJSONOutput(t *testing.T) {
	s := &syncServer{}
	srv := newSyncServer(t, s)
	s.resetBodies()
	td := setupSyncEnv(t, srv.URL, "tok-secret")
	if code := td.run("sync", "--json"); code != 0 {
		t.Fatalf("sync --json exit = %d, stderr=%q", code, td.stderr.String())
	}
	var out syncagent.Summary
	if err := json.Unmarshal(td.stdout.Bytes(), &out); err != nil {
		t.Fatalf("stdout not json: %v\n%s", err, td.stdout.String())
	}
	if out.StateID != "st_1" || out.Results == nil || len(out.Results) != 0 {
		t.Fatalf("summary = %+v", out)
	}
	if !strings.Contains(td.stdout.String(), `"results": []`) {
		t.Fatalf("results should be an empty array: %s", td.stdout.String())
	}
}

func TestSyncDryRunJSONNoWritesNoReport(t *testing.T) {
	s := &syncServer{}
	srv := newSyncServer(t, s)
	s.syncBody = `{"api_version":1,"tools":[{"kind":"tool","id":"codex","version":"1.0.0","install":{"driver":"nginx"},"blocked":"no asset"}]}`
	td := setupSyncEnv(t, srv.URL, "tok-secret")
	// dry-run with blocked item exits 1, but still emits a parseable JSON plan.
	code := td.run("sync", "--dry-run", "--json")
	if code != 1 {
		t.Fatalf("dry-run with blocked exit = %d, want 1", code)
	}
	if atomic.LoadInt32(&s.reportHits) != 0 {
		t.Fatal("dry-run reported results")
	}
	var out syncagent.Summary
	if err := json.Unmarshal(td.stdout.Bytes(), &out); err != nil {
		t.Fatalf("stdout not json: %v\n%s", err, td.stdout.String())
	}
	if !out.DryRun || len(out.Results) != 1 || out.Results[0].Status != "blocked" {
		t.Fatalf("summary = %+v", out)
	}
	if _, err := os.Stat(filepath.Join(td.home, "state")); !os.IsNotExist(err) {
		t.Fatal("dry-run created state dir")
	}
}

func TestSyncRejectedExits1(t *testing.T) {
	s := &syncServer{}
	srv := newSyncServer(t, s)
	s.syncStatus = 401
	s.syncBody = `{"error":"token tok-secret rejected"}`
	td := setupSyncEnv(t, srv.URL, "tok-secret")
	if code := td.run("sync"); code != 1 {
		t.Fatalf("sync 401 exit = %d, want 1", code)
	}
	if strings.Contains(td.stdout.String()+td.stderr.String(), "tok-secret") {
		t.Fatal("401 output leaked token")
	}
}

func TestSyncInvalidServerResponseExits1(t *testing.T) {
	s := &syncServer{}
	srv := newSyncServer(t, s)
	s.syncBody = `{"api_version":1,"tools":[]}` // missing state_id
	td := setupSyncEnv(t, srv.URL, "tok")
	if code := td.run("sync"); code != 1 {
		t.Fatalf("sync missing state id exit = %d, want 1", code)
	}
}

func TestSyncBlockedItemExits1AndReports(t *testing.T) {
	s := &syncServer{}
	srv := newSyncServer(t, s)
	s.syncBody = `{"api_version":1,"state_id":"st_1","tools":[{"kind":"tool","id":"codex","version":"1.0.0","install":{"driver":"nginx"},"blocked":"no asset"}]}`
	s.reportBody = `{}`
	td := setupSyncEnv(t, srv.URL, "tok")
	if code := td.run("sync"); code != 1 {
		t.Fatalf("sync blocked exit = %d, want 1", code)
	}
	if atomic.LoadInt32(&s.reportHits) != 1 {
		t.Fatalf("report hits = %d, want 1", s.reportHits)
	}
	if !strings.Contains(s.lastReport, `"status":"blocked"`) {
		t.Fatalf("report = %s", s.lastReport)
	}
}

func TestSyncConfigErrorsExit2(t *testing.T) {
	td := newTestDeps(t)
	if code := td.run("sync"); code != 2 {
		t.Fatalf("sync without config exit = %d, want 2", code)
	}
	cfgPath := filepath.Join(td.home, ".config", "ces", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte("[server]\nurl = \"https://x\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	td.stderr.Reset()
	if code := td.run("sync"); code != 2 {
		t.Fatalf("sync with invalid config exit = %d, want 2", code)
	}
}

func TestSyncLockBusyExits1BeforeHTTP(t *testing.T) {
	s := &syncServer{}
	srv := newSyncServer(t, s)
	s.resetBodies()
	td := setupSyncEnv(t, srv.URL, "tok")
	cfgDir := filepath.Join(td.home, ".config", "ces")
	guard, err := localstate.Acquire(cfgDir)
	if err != nil {
		t.Fatal(err)
	}
	defer guard.Close()
	if code := td.run("sync"); code != 1 {
		t.Fatalf("sync with busy lock exit = %d, want 1", code)
	}
	if atomic.LoadInt32(&s.syncHits) != 0 {
		t.Fatal("sync contacted server despite busy lock")
	}
	if _, err := os.Stat(filepath.Join(td.home, "state", "install_id")); !os.IsNotExist(err) {
		t.Fatal("busy lock modified install id")
	}
}
