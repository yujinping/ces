package install

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yujinping/ces/ces-cli/internal/inventory"
	"github.com/yujinping/ces/ces-cli/internal/localstate"
)

type scriptedRunner struct {
	calls [][]string
	steps []func(argv []string) (Output, error)
	idx   int
}

func (s *scriptedRunner) Run(ctx context.Context, argv []string, opts RunOptions) (Output, error) {
	s.calls = append(s.calls, append([]string(nil), argv...))
	if s.idx >= len(s.steps) {
		return Output{Stdout: []byte("1.2.3\n")}, nil
	}
	step := s.steps[s.idx]
	s.idx++
	return step(argv)
}

func containsAny(argv []string, banned ...string) string {
	for _, arg := range argv {
		for _, b := range banned {
			if arg == b || strings.HasSuffix(arg, "/"+b) {
				return arg
			}
		}
	}
	return ""
}

func TestNPMDriverInstallsExactVersionAndVerifies(t *testing.T) {
	r := &scriptedRunner{steps: []func([]string) (Output, error){
		func([]string) (Output, error) { return Output{}, nil },
		func([]string) (Output, error) { return Output{Stdout: []byte("1.2.3\n")}, nil },
	}}
	target := npmTarget("pkg")
	res, err := (&NPMDriver{}).Apply(context.Background(), ApplyRequest{
		Target:      target,
		Observation: inventory.Observation{Found: true, Version: "1.0.0", Owner: inventory.OwnerNPM},
	}, r)
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if res.Action != "upgraded" || res.From != "1.0.0" || res.To != "1.2.3" {
		t.Fatalf("result = %+v", res)
	}
	want := [][]string{
		{"npm", "install", "-g", "pkg@1.2.3"},
		{"pkg", "--version"},
	}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls = %v, want %v", r.calls, want)
	}
}

func TestNPMDriverScopedPackage(t *testing.T) {
	r := &scriptedRunner{steps: []func([]string) (Output, error){
		func([]string) (Output, error) { return Output{}, nil },
		func([]string) (Output, error) { return Output{Stdout: []byte("1.2.3\n")}, nil },
	}}
	target := npmTarget("codex")
	target.Install.NPM.Package = "@openai/codex@1.2.3"
	if _, err := (&NPMDriver{}).Apply(context.Background(), ApplyRequest{Target: target}, r); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if !reflect.DeepEqual(r.calls[0], []string{"npm", "install", "-g", "@openai/codex@1.2.3"}) {
		t.Fatalf("calls = %v", r.calls)
	}
}

func TestNPMDriverVerifyFailureRestoresOldVersion(t *testing.T) {
	r := &scriptedRunner{steps: []func([]string) (Output, error){
		func([]string) (Output, error) { return Output{}, nil },
		func([]string) (Output, error) { return Output{Stdout: []byte("9.9.9\n")}, nil },
		func([]string) (Output, error) { return Output{}, nil },
	}}
	target := npmTarget("pkg")
	_, err := (&NPMDriver{}).Apply(context.Background(), ApplyRequest{
		Target:      target,
		Observation: inventory.Observation{Found: true, Version: "1.0.0", Owner: inventory.OwnerNPM},
	}, r)
	if err == nil {
		t.Fatal("Apply() succeeded despite verify failure")
	}
	want := [][]string{
		{"npm", "install", "-g", "pkg@1.2.3"},
		{"pkg", "--version"},
		{"npm", "install", "-g", "pkg@1.0.0"},
	}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls = %v, want %v", r.calls, want)
	}
	if !strings.Contains(err.Error(), "restored pkg@1.0.0") {
		t.Fatalf("error = %v, want restore note", err)
	}
}

func TestNPMDriverVerifyFailureWithoutOldVersion(t *testing.T) {
	r := &scriptedRunner{steps: []func([]string) (Output, error){
		func([]string) (Output, error) { return Output{}, nil },
		func([]string) (Output, error) { return Output{Stdout: []byte("9.9.9\n")}, nil },
		func([]string) (Output, error) { return Output{}, nil },
	}}
	_, err := (&NPMDriver{}).Apply(context.Background(), ApplyRequest{Target: npmTarget("pkg")}, r)
	if err == nil {
		t.Fatal("Apply() succeeded")
	}
	want := [][]string{
		{"npm", "install", "-g", "pkg@1.2.3"},
		{"pkg", "--version"},
		{"npm", "uninstall", "-g", "pkg"},
	}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls = %v, want %v", r.calls, want)
	}
	if strings.Contains(err.Error(), "restored") {
		t.Fatalf("error claims restore without old version: %v", err)
	}
}

func TestNPMDriverRollbackFailureIsReported(t *testing.T) {
	r := &scriptedRunner{steps: []func([]string) (Output, error){
		func([]string) (Output, error) { return Output{}, nil },
		func([]string) (Output, error) { return Output{Stdout: []byte("9.9.9\n")}, nil },
		func([]string) (Output, error) { return Output{}, os.ErrPermission },
	}}
	_, err := (&NPMDriver{}).Apply(context.Background(), ApplyRequest{
		Target:      npmTarget("pkg"),
		Observation: inventory.Observation{Found: true, Version: "1.0.0", Owner: inventory.OwnerNPM},
	}, r)
	if err == nil || !strings.Contains(err.Error(), "rollback failed") {
		t.Fatalf("error = %v, want rollback failed", err)
	}
}

func TestBrewDriverUsesExactFormulaWithoutSearchOrUpgrade(t *testing.T) {
	r := &scriptedRunner{steps: []func([]string) (Output, error){
		func([]string) (Output, error) { return Output{}, os.ErrNotExist }, // not installed
		func([]string) (Output, error) { return Output{}, nil },
		func([]string) (Output, error) { return Output{Stdout: []byte("codex 1.2.3\n")}, nil },
	}}
	res, err := (&BrewDriver{}).Apply(context.Background(), ApplyRequest{
		Target: brewTarget("codex", "codex"),
	}, r)
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if res.Action != "installed" {
		t.Fatalf("result = %+v", res)
	}
	want := [][]string{
		{"brew", "list", "--versions", "codex"},
		{"brew", "install", "codex"},
		{"codex", "--version"},
	}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls = %v, want %v", r.calls, want)
	}
	for _, argv := range r.calls {
		if bad := containsAny(argv, "search", "upgrade"); bad != "" {
			t.Fatalf("brew argv contained banned token %q: %v", bad, argv)
		}
	}
}

func TestBrewDriverInstalledDifferentVersionBlocks(t *testing.T) {
	r := &scriptedRunner{steps: []func([]string) (Output, error){
		func([]string) (Output, error) { return Output{Stdout: []byte("codex 0.9.0\n")}, nil },
	}}
	_, err := (&BrewDriver{}).Apply(context.Background(), ApplyRequest{Target: brewTarget("codex", "codex")}, r)
	if !IsBlocked(err) {
		t.Fatalf("Apply() = %v, want blocked", err)
	}
	if len(r.calls) != 1 {
		t.Fatalf("brew calls = %v, want only list", r.calls)
	}
}

func TestBrewDriverVerifyFailureUninstallsNewFormula(t *testing.T) {
	r := &scriptedRunner{steps: []func([]string) (Output, error){
		func([]string) (Output, error) { return Output{}, os.ErrNotExist },
		func([]string) (Output, error) { return Output{}, nil },
		func([]string) (Output, error) { return Output{Stdout: []byte("0.0.1\n")}, nil },
		func([]string) (Output, error) { return Output{}, nil },
	}}
	_, err := (&BrewDriver{}).Apply(context.Background(), ApplyRequest{Target: brewTarget("codex", "codex")}, r)
	if err == nil {
		t.Fatal("Apply() succeeded after verify failure")
	}
	want := [][]string{
		{"brew", "list", "--versions", "codex"},
		{"brew", "install", "codex"},
		{"codex", "--version"},
		{"brew", "uninstall", "codex"},
	}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls = %v, want %v", r.calls, want)
	}
}

func TestSelfDriverExpandsWhitelistedPlaceholders(t *testing.T) {
	r := &scriptedRunner{steps: []func([]string) (Output, error){
		func([]string) (Output, error) { return Output{}, nil },
		func([]string) (Output, error) { return Output{Stdout: []byte("1.2.3\n")}, nil },
	}}
	target := selfTarget("mytool", []string{"mytool", "self-update", "--version", "{{version}}", "--bin", "{{command}}"})
	res, err := (&SelfDriver{}).Apply(context.Background(), ApplyRequest{
		Target:      target,
		Observation: inventory.Observation{Found: true, Version: "1.0.0", Owner: inventory.OwnerRelease},
	}, r)
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if res.Action != "upgraded" {
		t.Fatalf("action = %q", res.Action)
	}
	want := [][]string{
		{"mytool", "self-update", "--version", "1.2.3", "--bin", "mytool"},
		{"mytool", "--version"},
	}
	if !reflect.DeepEqual(r.calls, want) {
		t.Fatalf("calls = %v, want %v", r.calls, want)
	}
	for _, argv := range r.calls {
		if bad := containsAny(argv, "/bin/sh", "sh", "-c", "sudo"); bad != "" {
			t.Fatalf("self argv contained banned token %q: %v", bad, argv)
		}
	}
}

func TestSelfDriverVerifyFailureDoesNotClaimRollback(t *testing.T) {
	r := &scriptedRunner{steps: []func([]string) (Output, error){
		func([]string) (Output, error) { return Output{}, nil },
		func([]string) (Output, error) { return Output{Stdout: []byte("9.9.9\n")}, nil },
	}}
	_, err := (&SelfDriver{}).Apply(context.Background(), ApplyRequest{
		Target:      selfTarget("mytool", []string{"mytool", "self-update", "{{version}}"}),
		Observation: inventory.Observation{Found: true, Version: "1.0.0", Owner: inventory.OwnerRelease},
	}, r)
	if err == nil {
		t.Fatal("Apply() succeeded")
	}
	if strings.Contains(err.Error(), "restored") {
		t.Fatalf("error falsely claims restore: %v", err)
	}
	if !strings.Contains(err.Error(), "cannot be rolled back") {
		t.Fatalf("error = %v, want honest rollback note", err)
	}
}

func TestSelfDriverRejectsUnknownPlaceholder(t *testing.T) {
	r := &scriptedRunner{}
	_, err := (&SelfDriver{}).Apply(context.Background(), ApplyRequest{
		Target: selfTarget("mytool", []string{"mytool", "update", "{{evil}}"}),
	}, r)
	if err == nil {
		t.Fatal("Apply() accepted unknown placeholder")
	}
	if len(r.calls) != 0 {
		t.Fatalf("runner called for unknown placeholder: %v", r.calls)
	}
}

func TestApplierWritesManifestAfterSuccess(t *testing.T) {
	dir := t.TempDir()
	targetPath := writeTempFile(t, dir, "mytool", "old")
	artifact, blobs, _ := blobFor(t, []byte("#!/bin/sh\necho 1.2.3\n"))
	artifact.Format = "binary"
	stateDir := t.TempDir()
	store := localstate.Store{Dir: stateDir}
	runner := &fakeRunner{}
	applier := &Applier{
		Blobs:  blobs,
		Tx:     NewFileTransaction(stateDir),
		Store:  store,
		Runner: runner,
		Now:    func() time.Time { return time.Unix(3000, 0).UTC() },
	}
	target := releaseTarget(dir, "mytool", "1.2.3", artifact)
	res, err := applier.Apply(context.Background(), target, inventory.Observation{Found: true, Version: "1.0.0"})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if res.CommandPath != targetPath {
		t.Fatalf("CommandPath = %q", res.CommandPath)
	}
	m, err := store.ReadManifest()
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Entries) != 1 {
		t.Fatalf("manifest = %+v", m)
	}
	e := m.Entries[0]
	if e.ID != "mytool" || e.Version != "1.2.3" || e.Driver != "release" || e.CommandPath != targetPath {
		t.Fatalf("manifest entry = %+v", e)
	}
	if len(e.Files) == 0 || e.Files[0] != targetPath {
		t.Fatalf("manifest files = %v", e.Files)
	}
	if !e.InstalledAt.Equal(time.Unix(3000, 0).UTC()) {
		t.Fatalf("InstalledAt = %v", e.InstalledAt)
	}
}

func TestApplierDoesNotWriteManifestOnFailure(t *testing.T) {
	dir := t.TempDir()
	writeTempFile(t, dir, "mytool", "old")
	artifact, blobs, _ := blobFor(t, []byte("new binary"))
	artifact.Format = "binary"
	stateDir := t.TempDir()
	store := localstate.Store{Dir: stateDir}
	runner := &fakeRunner{run: func([]string) (Output, error) { return Output{}, os.ErrPermission }}
	applier := &Applier{
		Blobs:  blobs,
		Tx:     NewFileTransaction(stateDir),
		Store:  store,
		Runner: runner,
	}
	target := releaseTarget(dir, "mytool", "1.2.3", artifact)
	if _, err := applier.Apply(context.Background(), target, inventory.Observation{}); err == nil {
		t.Fatal("Apply() succeeded")
	}
	if _, err := os.Stat(filepath.Join(stateDir, "manifest.json")); !os.IsNotExist(err) {
		t.Fatalf("manifest written on failure")
	}
}

func TestApplierUpdatesExistingManifestEntry(t *testing.T) {
	dir := t.TempDir()
	writeTempFile(t, dir, "mytool", "old")
	artifact, blobs, _ := blobFor(t, []byte("#!/bin/sh\necho 1.2.3\n"))
	artifact.Format = "binary"
	stateDir := t.TempDir()
	store := localstate.Store{Dir: stateDir}
	if err := store.WriteManifest(localstate.Manifest{Entries: []localstate.ManifestEntry{
		{Kind: "tool", ID: "mytool", Version: "1.0.0", Driver: "release", CommandPath: "/old", Files: []string{"/old"}},
	}}); err != nil {
		t.Fatal(err)
	}
	applier := &Applier{Blobs: blobs, Tx: NewFileTransaction(stateDir), Store: store, Runner: &fakeRunner{}}
	target := releaseTarget(dir, "mytool", "1.2.3", artifact)
	if _, err := applier.Apply(context.Background(), target, inventory.Observation{}); err != nil {
		t.Fatal(err)
	}
	m, _ := store.ReadManifest()
	if len(m.Entries) != 1 || m.Entries[0].Version != "1.2.3" {
		t.Fatalf("manifest = %+v", m)
	}
}
