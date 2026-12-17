package install

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yujinping/ces/ces-cli/internal/inventory"
	"github.com/yujinping/ces/internal/protocol"
)

func npmTarget(command string) protocol.ToolTarget {
	return protocol.ToolTarget{
		Kind: "tool", ID: "pkg", Version: "1.2.3",
		Install: protocol.InstallSpec{Driver: protocol.DriverNPM, NPM: &protocol.NPMSpec{Package: "pkg@1.2.3", Command: command}},
	}
}

func brewTarget(formula, command string) protocol.ToolTarget {
	return protocol.ToolTarget{
		Kind: "tool", ID: formula, Version: "1.2.3",
		Install: protocol.InstallSpec{Driver: protocol.DriverBrew, Brew: &protocol.BrewSpec{Formula: formula, Version: "1.2.3", Command: command}},
	}
}

func selfTarget(command string, update []string) protocol.ToolTarget {
	return protocol.ToolTarget{
		Kind: "tool", ID: "mytool", Version: "1.2.3",
		Install: protocol.InstallSpec{Driver: protocol.DriverSelf, Self: &protocol.SelfSpec{Command: command, Update: update}},
	}
}

func mustMkdir(t *testing.T, parts ...string) string {
	t.Helper()
	p := filepath.Join(parts...)
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func mustWrite(t *testing.T, path string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPolicyBlocks(t *testing.T) {
	base := t.TempDir()
	relDir := mustMkdir(t, base, "rel")
	npmBin := mustMkdir(t, base, "npmbin")
	npmPath := mustWrite(t, filepath.Join(npmBin, "tool"))
	brewBin := mustMkdir(t, base, "brewbin")
	brewCellarOther := mustMkdir(t, base, "Cellar", "other", "1.0", "bin")
	brewRealOther := mustWrite(t, filepath.Join(brewCellarOther, "codex"))
	brewPath := mustWrite(t, filepath.Join(brewBin, "codex"))

	roDir := mustMkdir(t, base, "readonly")
	if err := os.Chmod(roDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })
	symlinkDir := mustMkdir(t, base, "symlink")
	if err := os.Symlink(filepath.Join(relDir, "nowhere"), filepath.Join(symlinkDir, "tool")); err != nil {
		t.Fatal(err)
	}

	releaseTargetIn := func(dir string) protocol.ToolTarget {
		return releaseTarget(dir, "tool", "1.2.3", protocol.Artifact{})
	}

	cases := []struct {
		name   string
		target protocol.ToolTarget
		obs    inventory.Observation
		policy Policy
	}{
		{
			name:   "release in Cellar",
			target: releaseTargetIn(relDir),
			obs:    inventory.Observation{Found: true, Owner: inventory.OwnerBrew, Path: "/opt/homebrew/bin/codex", RealPath: "/opt/homebrew/Cellar/codex/1.0/bin/codex"},
		},
		{
			name:   "release in node_modules",
			target: releaseTargetIn(relDir),
			obs:    inventory.Observation{Found: true, Owner: inventory.OwnerNPM, Path: "/usr/local/bin/codex", RealPath: "/usr/local/lib/node_modules/pkg/bin/codex"},
		},
		{
			name:   "npm over release file",
			target: npmTarget("tool"),
			obs:    inventory.Observation{Found: true, Owner: inventory.OwnerRelease, Path: npmPath, RealPath: npmPath},
		},
		{
			name:   "brew over non-matching formula",
			target: brewTarget("codex", "codex"),
			obs:    inventory.Observation{Found: true, Owner: inventory.OwnerBrew, Path: brewPath, RealPath: brewRealOther},
		},
		{
			name:   "brew over release file",
			target: brewTarget("codex", "codex"),
			obs:    inventory.Observation{Found: true, Owner: inventory.OwnerRelease, Path: brewPath, RealPath: brewPath},
		},
		{
			name:   "release read-only dir",
			target: releaseTargetIn(roDir),
		},
		{
			name:   "release other owner",
			target: releaseTargetIn(relDir),
			policy: Policy{OwnerOf: func(string) (uint32, error) { return 999999, nil }},
		},
		{
			name: "sudo in verify",
			target: func() protocol.ToolTarget {
				tg := releaseTargetIn(relDir)
				tg.Verify = []string{"sudo", "tool", "--version"}
				return tg
			}(),
		},
		{
			name:   "sudo in self update",
			target: selfTarget("mytool", []string{"sudo", "mytool", "update"}),
		},
		{
			name:   "shell in self update",
			target: selfTarget("mytool", []string{"/bin/sh", "-c", "mytool update"}),
		},
		{
			name:   "unresolved symlink",
			target: releaseTargetIn(relDir),
			obs:    inventory.Observation{Found: true, Owner: inventory.OwnerRelease, Path: "/tmp/x/tool", RealPath: "/tmp/x/tool", Unresolved: true},
		},
		{
			name:   "release target is symlink",
			target: releaseTargetIn(symlinkDir),
		},
		{
			name:   "self over brew",
			target: selfTarget("codex", []string{"codex", "update"}),
			obs:    inventory.Observation{Found: true, Owner: inventory.OwnerBrew, Path: brewPath, RealPath: brewRealOther},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.policy.Check(tc.target, tc.obs)
			if err == nil {
				t.Fatal("Check() = nil, want blocked")
			}
			if !IsBlocked(err) {
				t.Fatalf("Check() = %v, want BlockedError", err)
			}
			var blockedErr *BlockedError
			if !errors.As(err, &blockedErr) || blockedErr.Reason == "" {
				t.Fatalf("BlockedError has empty reason: %v", err)
			}
		})
	}
}

func TestPolicyAllows(t *testing.T) {
	base := t.TempDir()
	relDir := mustMkdir(t, base, "rel")
	relFile := mustWrite(t, filepath.Join(relDir, "tool"))
	npmBin := mustMkdir(t, base, "npmbin")
	npmRealDir := mustMkdir(t, base, "node_modules", "pkg", "bin")
	npmReal := mustWrite(t, filepath.Join(npmRealDir, "tool"))
	npmPath := mustWrite(t, filepath.Join(npmBin, "tool"))
	brewBin := mustMkdir(t, base, "brewbin")
	brewCellar := mustMkdir(t, base, "Cellar", "codex", "1.0", "bin")
	brewReal := mustWrite(t, filepath.Join(brewCellar, "codex"))
	brewPath := mustWrite(t, filepath.Join(brewBin, "codex"))

	cases := []struct {
		name   string
		target protocol.ToolTarget
		obs    inventory.Observation
	}{
		{"release normal", releaseTarget(relDir, "tool", "1.2.3", protocol.Artifact{}), inventory.Observation{Found: true, Owner: inventory.OwnerRelease, Path: relFile, RealPath: relFile}},
		{"release fresh", releaseTarget(relDir, "newtool", "1.2.3", protocol.Artifact{}), inventory.Observation{}},
		{"npm npm path", npmTarget("tool"), inventory.Observation{Found: true, Owner: inventory.OwnerNPM, Path: npmPath, RealPath: npmReal}},
		{"npm fresh", npmTarget("tool"), inventory.Observation{}},
		{"brew matching formula", brewTarget("codex", "codex"), inventory.Observation{Found: true, Owner: inventory.OwnerBrew, Path: brewPath, RealPath: brewReal}},
		{"brew fresh", brewTarget("codex", "codex"), inventory.Observation{}},
		{"self release path", selfTarget("tool", []string{"tool", "update", "{{version}}"}), inventory.Observation{Found: true, Owner: inventory.OwnerRelease, Path: relFile, RealPath: relFile}},
		{"self managed path", selfTarget("tool", []string{"tool", "update", "{{version}}"}), inventory.Observation{Found: true, Owner: inventory.OwnerCES, Path: relFile, RealPath: relFile, Managed: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := (Policy{}).Check(tc.target, tc.obs); err != nil {
				t.Fatalf("Check() = %v, want nil", err)
			}
		})
	}
}
