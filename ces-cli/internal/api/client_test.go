package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yujinping/ces/internal/protocol"
)

func testBase(t *testing.T, h http.Handler) (*url.URL, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u, srv
}

func TestSyncRequestShape(t *testing.T) {
	var gotMethod, gotPath, gotAuth, gotCT string
	var gotReq protocol.SyncRequest
	base, _ := testBase(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotCT = r.Header.Get("Content-Type")
		if err := json.NewDecoder(r.Body).Decode(&gotReq); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"api_version":1,"state_id":"st_1","tools":[]}`))
	}))
	client := &Client{BaseURL: base, Token: "tok-secret"}
	resp, err := client.Sync(context.Background(), protocol.SyncRequest{
		APIVersion: protocol.APIVersion,
		Machine:    protocol.MachineInfo{InstallID: "id-1", OS: "darwin", Arch: "amd64", Hostname: "h", ClientVersion: "1.0.0"},
		Inventory:  []protocol.InventoryItem{},
	})
	if err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	if resp.StateID != "st_1" || len(resp.Tools) != 0 {
		t.Fatalf("resp = %+v", resp)
	}
	if gotMethod != http.MethodPost || gotPath != "/api/v1/sync" {
		t.Fatalf("request = %s %s", gotMethod, gotPath)
	}
	if gotAuth != "Bearer tok-secret" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	if !strings.HasPrefix(gotCT, "application/json") {
		t.Fatalf("Content-Type = %q", gotCT)
	}
	if gotReq.Machine.InstallID != "id-1" || gotReq.APIVersion != 1 {
		t.Fatalf("decoded request = %+v", gotReq)
	}
}

func TestSyncDryRunAllowsEmptyStateID(t *testing.T) {
	base, _ := testBase(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"api_version":1,"tools":[]}`))
	}))
	client := &Client{BaseURL: base, Token: "tok"}
	resp, err := client.Sync(context.Background(), protocol.SyncRequest{
		APIVersion: protocol.APIVersion,
		DryRun:     true,
		Machine:    protocol.MachineInfo{OS: "darwin", Arch: "amd64"},
	})
	if err != nil {
		t.Fatalf("Sync(dry-run) error = %v", err)
	}
	if resp.StateID != "" {
		t.Fatalf("StateID = %q", resp.StateID)
	}
}

func TestSyncRejectedStatuses(t *testing.T) {
	for _, code := range []int{401, 403, 409} {
		code := code
		t.Run(http.StatusText(code), func(t *testing.T) {
			base, _ := testBase(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(code)
				_, _ = w.Write([]byte(`{"error":"denied","token":"tok-secret"}`))
			}))
			client := &Client{BaseURL: base, Token: "tok-secret"}
			_, err := client.Sync(context.Background(), protocol.SyncRequest{
				APIVersion: protocol.APIVersion,
				Machine:    protocol.MachineInfo{InstallID: "id", OS: "darwin", Arch: "amd64"},
			})
			if !errors.Is(err, ErrRejected) {
				t.Fatalf("Sync() = %v, want ErrRejected", err)
			}
			if strings.Contains(err.Error(), "tok-secret") {
				t.Fatalf("error leaks token: %v", err)
			}
		})
	}
}

func TestSyncErrorResponses(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		ct     string
		check  func(error) bool
	}{
		{"server error", 500, `{"error":"boom"}`, "application/json", func(err error) bool { return errors.Is(err, ErrUnexpectedStatus) }},
		{"bad json", 200, `{`, "application/json", func(err error) bool { return errors.Is(err, ErrInvalidResponse) }},
		{"trailing garbage", 200, `{"api_version":1,"state_id":"s","tools":[]} trailing`, "application/json", func(err error) bool { return errors.Is(err, ErrInvalidResponse) }},
		{"not json content type", 200, `{"api_version":1,"state_id":"s","tools":[]}`, "text/html", func(err error) bool { return errors.Is(err, ErrNotJSON) }},
		{"missing state id", 200, `{"api_version":1,"tools":[]}`, "application/json", func(err error) bool {
			return errors.Is(err, ErrInvalidResponse) && errors.Is(err, protocol.ErrMissingStateID)
		}},
		{"wrong api version", 200, `{"api_version":2,"state_id":"s","tools":[]}`, "application/json", func(err error) bool { return errors.Is(err, protocol.ErrInvalidVersion) }},
		{"unknown field", 200, `{"api_version":1,"state_id":"s","tools":[],"shell":"rm -rf /"}`, "application/json", func(err error) bool { return errors.Is(err, ErrInvalidResponse) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base, _ := testBase(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.ct)
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			client := &Client{BaseURL: base, Token: "tok"}
			_, err := client.Sync(context.Background(), protocol.SyncRequest{
				APIVersion: protocol.APIVersion,
				Machine:    protocol.MachineInfo{InstallID: "id", OS: "darwin", Arch: "amd64"},
			})
			if err == nil {
				t.Fatal("Sync() succeeded, want error")
			}
			if !tc.check(err) {
				t.Fatalf("Sync() error = %v", err)
			}
		})
	}
}

func TestSyncResponseTooLarge(t *testing.T) {
	base, _ := testBase(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"api_version":1,"state_id":"s","tools":[]}` + strings.Repeat(" ", 1024)))
	}))
	client := &Client{BaseURL: base, Token: "tok", MaxBody: 16}
	_, err := client.Sync(context.Background(), protocol.SyncRequest{
		APIVersion: protocol.APIVersion,
		Machine:    protocol.MachineInfo{InstallID: "id", OS: "darwin", Arch: "amd64"},
	})
	if !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("Sync() = %v, want ErrResponseTooLarge", err)
	}
}

func TestSyncTimeout(t *testing.T) {
	base, _ := testBase(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"api_version":1,"state_id":"s","tools":[]}`))
	}))
	client := &Client{BaseURL: base, Token: "tok", HTTP: &http.Client{Timeout: 20 * time.Millisecond}}
	_, err := client.Sync(context.Background(), protocol.SyncRequest{
		APIVersion: protocol.APIVersion,
		Machine:    protocol.MachineInfo{InstallID: "id", OS: "darwin", Arch: "amd64"},
	})
	if err == nil {
		t.Fatal("Sync() succeeded on timeout")
	}
}

func TestSyncBlocksCrossHostRedirect(t *testing.T) {
	var otherHits int32
	otherBase, _ := testBase(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&otherHits, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"api_version":1,"state_id":"evil","tools":[]}`))
	}))
	base, _ := testBase(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, otherBase.String()+"/api/v1/sync", http.StatusTemporaryRedirect)
	}))
	client := &Client{BaseURL: base, Token: "tok"}
	_, err := client.Sync(context.Background(), protocol.SyncRequest{
		APIVersion: protocol.APIVersion,
		Machine:    protocol.MachineInfo{InstallID: "id", OS: "darwin", Arch: "amd64"},
	})
	if !errors.Is(err, ErrRedirectBlocked) {
		t.Fatalf("Sync() = %v, want ErrRedirectBlocked", err)
	}
	if atomic.LoadInt32(&otherHits) != 0 {
		t.Fatal("cross-host redirect target was contacted")
	}
}

func TestErrorDoesNotLeakURLSecrets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	u.User = url.UserPassword("user", "secretpw")
	u.Path = "/base"
	u.RawQuery = "api_key=leakme"
	client := &Client{BaseURL: u, Token: "tok"}
	_, err := client.Sync(context.Background(), protocol.SyncRequest{
		APIVersion: protocol.APIVersion,
		Machine:    protocol.MachineInfo{InstallID: "id", OS: "darwin", Arch: "amd64"},
	})
	if err == nil {
		t.Fatal("Sync() succeeded")
	}
	for _, leak := range []string{"secretpw", "leakme", "tok"} {
		if strings.Contains(err.Error(), leak) {
			t.Fatalf("error %q leaks %q", err.Error(), leak)
		}
	}
}

func TestReport(t *testing.T) {
	var gotPath, gotAuth string
	var gotReq protocol.SyncReportRequest
	var hits int32
	base, _ := testBase(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&gotReq); err != nil {
			t.Errorf("decode: %v", err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	client := &Client{BaseURL: base, Token: "tok"}
	req := protocol.SyncReportRequest{
		APIVersion: protocol.APIVersion,
		StateID:    "st_9",
		Results: []protocol.SyncResult{
			{Surface: "tool", Kind: "tool", ID: "codex", Action: "upgraded", Status: "ok", From: "1.0.0", To: "1.1.0"},
			{Surface: "client", Kind: "client", ID: "ces", Action: "updated", Status: "ok"},
		},
	}
	if err := client.Report(context.Background(), req); err != nil {
		t.Fatalf("Report() error = %v", err)
	}
	if gotPath != "/api/v1/sync/report" || gotAuth != "Bearer tok" {
		t.Fatalf("path=%q auth=%q", gotPath, gotAuth)
	}
	if gotReq.StateID != "st_9" || len(gotReq.Results) != 2 || gotReq.Results[1].Surface != "client" {
		t.Fatalf("report request = %+v", gotReq)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("report made %d requests", hits)
	}
}

func TestReportRejectedNoRetry(t *testing.T) {
	var hits int32
	base, _ := testBase(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	client := &Client{BaseURL: base, Token: "tok"}
	err := client.Report(context.Background(), protocol.SyncReportRequest{
		APIVersion: protocol.APIVersion,
		StateID:    "st",
		Results:    []protocol.SyncResult{{Surface: "tool", Kind: "tool", ID: "x", Action: "installed", Status: "ok"}},
	})
	if !errors.Is(err, ErrRejected) {
		t.Fatalf("Report() = %v, want ErrRejected", err)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("report retried: %d hits", hits)
	}
}

func TestReportValidatesLocally(t *testing.T) {
	var hits int32
	base, _ := testBase(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
	}))
	client := &Client{BaseURL: base, Token: "tok"}
	err := client.Report(context.Background(), protocol.SyncReportRequest{
		APIVersion: protocol.APIVersion,
		StateID:    "",
		Results:    []protocol.SyncResult{{Surface: "tool", Kind: "tool", ID: "x", Action: "installed", Status: "ok"}},
	})
	if !errors.Is(err, protocol.ErrMissingStateID) {
		t.Fatalf("Report() = %v, want ErrMissingStateID", err)
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatal("invalid report was sent")
	}
}

func TestSafeLocationKeepsHostAndPathOnly(t *testing.T) {
	u, err := url.Parse("http://user:pass@example.com:8080")
	if err != nil {
		t.Fatal(err)
	}
	u = u.JoinPath("api/v1/sync")
	u.RawQuery = "token=secret"
	if got := safeLocation(u); got != "example.com:8080/api/v1/sync" {
		t.Fatalf("safeLocation() = %q, want example.com:8080/api/v1/sync", got)
	}
}
