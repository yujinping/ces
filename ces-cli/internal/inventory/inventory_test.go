package inventory

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/yujinping/ces/ces-cli/internal/localstate"
	"github.com/yujinping/ces/internal/protocol"
)

type fakeRunner struct {
	gotArgv []string
	out     Output
	err     error
	calls   int
}

func (f *fakeRunner) Run(ctx context.Context, argv []string, opts RunOptions) (Output, error) {
	f.calls++
	f.gotArgv = append([]string(nil), argv...)
	return f.out, f.err
}

func releaseTarget(dir, command string) protocol.ToolTarget {
	return protocol.ToolTarget{
		Kind:    "tool",
		ID:      "mytool",
		Version: "1.2.3",
		Install: protocol.InstallSpec{
			Driver: protocol.DriverRelease,
			Release: &protocol.ReleaseSpec{
				Command: command,
				Dir:     dir,
			},
		},
	}
}

func writeScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestProbeFindsVersion(t *testing.T) {
	dir := t.TempDir()
	script := writeScript(t, dir, "mytool", "#!/bin/sh\necho 1.2.3\n")
	t.Setenv("PATH", dir)
	p := Prober{Timeout: 30 * time.Second}
	obs, err := p.Probe(context.Background(), releaseTarget(dir, "mytool"))
	if err != nil {
		t.Fatalf("Probe() error = %v", err)
	}
	if !obs.Found || obs.Version != "1.2.3" {
		t.Fatalf("obs = %+v, want Found with 1.2.3", obs)
	}
	if obs.Path != script {
		t.Fatalf("Path = %q, want %q", obs.Path, script)
	}
	wantReal, err := filepath.EvalSymlinks(script)
	if err != nil {
		t.Fatal(err)
	}
	if obs.RealPath != wantReal {
		t.Fatalf("RealPath = %q, want %q", obs.RealPath, wantReal)
	}
	if obs.Owner != "release" {
		t.Fatalf("Owner = %q, want release", obs.Owner)
	}
	if obs.Managed {
		t.Fatalf("Managed = true, want false")
	}
}

func TestProbeExplicitVerifyArgvNotRewritten(t *testing.T) {
	dir := t.TempDir()
	script := writeScript(t, dir, "tool", "#!/bin/sh\necho 4.5.6\n")
	runner := &fakeRunner{out: Output{Stdout: []byte("4.5.6\n")}}
	p := Prober{
		LookPath: func(name string) (string, error) { return script, nil },
		Runner:   runner,
	}
	target := releaseTarget(dir, "tool")
	target.Verify = []string{"tool", "version"}
	obs, err := p.Probe(context.Background(), target)
	if err != nil {
		t.Fatalf("Probe() error = %v", err)
	}
	if !reflect.DeepEqual(runner.gotArgv, []string{"tool", "version"}) {
		t.Fatalf("verify argv = %v, want [tool version]", runner.gotArgv)
	}
	if obs.Version != "4.5.6" {
		t.Fatalf("Version = %q", obs.Version)
	}
}

func TestProbeDefaultVerifyUsesVersionFlag(t *testing.T) {
	dir := t.TempDir()
	script := writeScript(t, dir, "tool", "#!/bin/sh\necho 1.0.0\n")
	runner := &fakeRunner{out: Output{Stdout: []byte("1.0.0\n")}}
	p := Prober{
		LookPath:     func(name string) (string, error) { return script, nil },
		EvalSymlinks: func(p string) (string, error) { return p, nil },
		Runner:       runner,
	}
	if _, err := p.Probe(context.Background(), releaseTarget(dir, "tool")); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(runner.gotArgv, []string{script, "--version"}) {
		t.Fatalf("verify argv = %v", runner.gotArgv)
	}
}

func TestProbeNotFound(t *testing.T) {
	p := Prober{
		LookPath: func(name string) (string, error) { return "", errors.New("not found") },
		Runner:   &fakeRunner{err: errors.New("must not run")},
	}
	obs, err := p.Probe(context.Background(), releaseTarget(t.TempDir(), "missing"))
	if err != nil {
		t.Fatalf("Probe() error = %v, want nil", err)
	}
	if obs != (Observation{}) {
		t.Fatalf("obs = %+v, want zero", obs)
	}
}

func TestProbeRunnerErrorIsError(t *testing.T) {
	dir := t.TempDir()
	script := writeScript(t, dir, "tool", "#!/bin/sh\necho 1\n")
	for _, err := range []error{errors.New("timeout"), errors.New("output too large")} {
		p := Prober{
			LookPath: func(string) (string, error) { return script, nil },
			Runner:   &fakeRunner{err: err},
		}
		if _, got := p.Probe(context.Background(), releaseTarget(dir, "tool")); got == nil {
			t.Fatalf("Probe() = nil error for runner error %v", err)
		}
	}
}

func TestOwnerClassification(t *testing.T) {
	cases := []struct {
		name      string
		path      string
		realPath  string
		targetDir string
		manifest  localstate.Manifest
		wantOwner string
		wantMgd   bool
	}{
		{"brew cellar", "/opt/homebrew/bin/codex", "/opt/homebrew/Cellar/codex/1.0/bin/codex", "/usr/local/bin", localstate.Manifest{}, "brew", false},
		{"npm node_modules", "/usr/local/bin/codex", "/usr/local/lib/node_modules/@openai/codex/bin/codex", "/usr/local/bin", localstate.Manifest{}, "npm", false},
		{"release dir", "/tmp/tools/codex", "/tmp/tools/codex", "/tmp/tools", localstate.Manifest{}, "release", false},
		{"other", "/usr/bin/codex", "/usr/bin/codex", "/tmp/tools", localstate.Manifest{}, "other", false},
		{"managed", "/tmp/tools/codex", "/tmp/tools/codex", "/tmp/tools", localstate.Manifest{Entries: []localstate.ManifestEntry{{
			Kind: "tool", ID: "mytool", Version: "1.2.3", Driver: "release", CommandPath: "/tmp/tools/codex", Files: []string{"/tmp/tools/codex"},
		}}}, "ces", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := Prober{
				LookPath:     func(string) (string, error) { return tc.path, nil },
				EvalSymlinks: func(string) (string, error) { return tc.realPath, nil },
				Runner:       &fakeRunner{out: Output{Stdout: []byte("1.2.3\n")}},
				Manifest:     tc.manifest,
			}
			target := releaseTarget(tc.targetDir, "codex")
			obs, err := p.Probe(context.Background(), target)
			if err != nil {
				t.Fatal(err)
			}
			if obs.Owner != tc.wantOwner || obs.Managed != tc.wantMgd {
				t.Fatalf("owner=%q managed=%v, want %q %v", obs.Owner, obs.Managed, tc.wantOwner, tc.wantMgd)
			}
		})
	}
}

func TestProbeUnresolvedSymlinkIsMarked(t *testing.T) {
	dir := t.TempDir()
	p := Prober{
		LookPath:     func(string) (string, error) { return "/usr/local/bin/tool", nil },
		EvalSymlinks: func(string) (string, error) { return "", errors.New("dangling") },
		Runner:       &fakeRunner{out: Output{Stdout: []byte("1.2.3\n")}},
	}
	obs, err := p.Probe(context.Background(), releaseTarget(dir, "tool"))
	if err != nil {
		t.Fatal(err)
	}
	if obs.RealPath != obs.Path {
		t.Fatalf("RealPath = %q, want Path %q", obs.RealPath, obs.Path)
	}
	if !obs.Unresolved {
		t.Fatal("Unresolved = false, want true")
	}
}

func TestInventoryUsesSummaryAndManifestOnly(t *testing.T) {
	var called bool
	p := Prober{
		LookPath: func(string) (string, error) { called = true; return "", errors.New("must not look up") },
		Runner:   &fakeRunner{err: errors.New("must not run")},
		Previous: []protocol.InventoryItem{
			{Kind: "tool", ID: "b", Version: "1.0.0", Path: "/bin/b", Managed: true},
			{Kind: "tool", ID: "a", Version: "0.9.0", Path: "/bin/a", Managed: true},
		},
		Manifest: localstate.Manifest{Entries: []localstate.ManifestEntry{
			{Kind: "tool", ID: "a", Version: "1.1.0", CommandPath: "/bin/a", Driver: "release", Files: []string{"/bin/a"}},
			{Kind: "tool", ID: "c", Version: "2.0.0", CommandPath: "/bin/c", Driver: "npm", Files: []string{"/bin/c"}},
		}},
	}
	items, err := p.Inventory(context.Background())
	if err != nil {
		t.Fatalf("Inventory() error = %v", err)
	}
	if called {
		t.Fatal("Inventory called LookPath")
	}
	if len(items) != 3 {
		t.Fatalf("items = %+v", items)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	if items[0].ID != "a" || items[0].Version != "1.1.0" || !items[0].Managed {
		t.Fatalf("manifest should win for a: %+v", items[0])
	}
	if items[1].ID != "b" || items[2].ID != "c" {
		t.Fatalf("items = %+v", items)
	}
}

func TestInventoryEmptyWithoutHistoryDoesNotTouchPATH(t *testing.T) {
	dir := t.TempDir()
	writeScript(t, dir, "untrusted", "#!/bin/sh\necho pwned > /tmp/ces-inventory-pwned\n")
	t.Setenv("PATH", dir)
	p := Prober{LookPath: func(string) (string, error) {
		t.Fatal("LookPath called with empty history")
		return "", nil
	}}
	items, err := p.Inventory(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("items = %+v, want empty", items)
	}
	if _, err := os.Stat("/tmp/ces-inventory-pwned"); err == nil {
		t.Fatal("inventory executed a PATH script")
	}
}

func TestExecRunnerUsesArgvWithoutShell(t *testing.T) {
	runner := ExecRunner{}
	out, err := runner.Run(context.Background(), []string{"/bin/echo", "$(echo hi)"}, RunOptions{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if strings.TrimSpace(string(out.Stdout)) != "$(echo hi)" {
		t.Fatalf("stdout = %q, shell expansion happened", out.Stdout)
	}
}

func TestExecRunnerTimeoutAndOutputCap(t *testing.T) {
	runner := ExecRunner{}
	_, err := runner.Run(context.Background(), []string{"/bin/sleep", "1"}, RunOptions{Timeout: 20 * time.Millisecond})
	if err == nil {
		t.Fatal("Run() succeeded on timeout")
	}
	_, err = runner.Run(context.Background(), []string{"/bin/echo", strings.Repeat("x", 4096)}, RunOptions{Timeout: 5 * time.Second, MaxOutput: 16})
	if err == nil {
		t.Fatal("Run() succeeded with oversized output")
	}
}
