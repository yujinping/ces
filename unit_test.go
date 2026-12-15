package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sampleUnit() Unit {
	return Unit{
		Kind:    "tool",
		ID:      "rust-anything",
		Manager: "release",
		Source: Source{
			Repo:  "erkamyaman/rust-anything",
			Tag:   "v$VERSION",
			Asset: "rust-anything-v$VERSION-$TRIPLE.tar.gz",
			Sums:  "SHA256SUMS",
		},
		Version: "6.1.0",
		Artifacts: map[string]Artifact{
			"darwin-amd64": {Name: "rust-anything-v6.1.0-x86_64-apple-darwin.tar.gz", SHA256: strings.Repeat("a", 64)},
		},
		Install:   InstallSpec{Cmd: "rust-anything", Dir: "~/.local/bin"},
		VerifyCmd: "rust-anything --version",
		Machines:  []string{"*"},
	}
}

func TestUnitRoundTrip(t *testing.T) {
	root := t.TempDir()
	u := sampleUnit()
	if err := saveUnit(root, u); err != nil {
		t.Fatalf("saveUnit: %v", err)
	}
	got, err := loadToolsDir(root)
	if err != nil {
		t.Fatalf("loadToolsDir: %v", err)
	}
	if len(got) != 1 || got[0].ID != u.ID || got[0].Version != u.Version {
		t.Fatalf("round trip 不一致: %+v", got)
	}
	if _, statErr := os.Stat(filepath.Join(root, toolsDirName, "rust-anything.json")); statErr != nil {
		t.Fatalf("tools/<id>.json 未落盘: %v", statErr)
	}
}

func TestLoadToolsDirMissing(t *testing.T) {
	units, err := loadToolsDir(t.TempDir())
	if err != nil {
		t.Fatalf("不存在的 tools/ 应返回空: %v", err)
	}
	if len(units) != 0 {
		t.Fatalf("期望空列表，实际 %d 条", len(units))
	}
}

func TestLoadToolsDirRejectsIDMismatch(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, toolsDirName), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"kind":"tool","id":"other","manager":"release","version":"1.0.0","install":{"cmd":"x"}}`
	if err := os.WriteFile(filepath.Join(root, toolsDirName, "mine.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadToolsDir(root); err == nil {
		t.Fatal("id 与文件名不一致应报错")
	}
}

func TestValidateUnitRejects(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Unit)
	}{
		{"kind", func(u *Unit) { u.Kind = "skill" }},
		{"id", func(u *Unit) { u.ID = "Bad_ID" }},
		{"manager", func(u *Unit) { u.Manager = "aqua" }},
		{"version", func(u *Unit) { u.Version = "v6.1" }},
		{"platform", func(u *Unit) {
			u.Artifacts = map[string]Artifact{"darwin": {Name: "x", SHA256: strings.Repeat("a", 64)}}
		}},
		{"sha256", func(u *Unit) {
			u.Artifacts = map[string]Artifact{"darwin-amd64": {Name: "x", SHA256: "abc"}}
		}},
		{"asset name", func(u *Unit) {
			u.Artifacts = map[string]Artifact{"darwin-amd64": {Name: "", SHA256: strings.Repeat("a", 64)}}
		}},
		{"install.cmd", func(u *Unit) { u.Install = InstallSpec{} }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u := sampleUnit()
			c.mutate(&u)
			if err := validateUnit(u); err == nil {
				t.Fatalf("%s 应校验失败", c.name)
			}
		})
	}
}

func TestValidateUnitAccepts(t *testing.T) {
	if err := validateUnit(sampleUnit()); err != nil {
		t.Fatalf("合法 unit 被拒: %v", err)
	}
	u := sampleUnit()
	u.Version = "1.0.0-rc.1+build.2"
	u.Artifacts = nil
	u.Machines = nil
	if err := validateUnit(u); err != nil {
		t.Fatalf("预发布版本被拒: %v", err)
	}
}
