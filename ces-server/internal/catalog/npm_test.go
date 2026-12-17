package catalog

import (
	"testing"

	"github.com/yujinping/ces/internal/protocol"
)

func TestBuildTargetNPM(t *testing.T) {
	install := InstallDesc{Driver: protocol.DriverNPM, Package: "@scope/pkg", Command: "pkg"}
	target := BuildTarget("pkg", install, VersionView{Version: "1.2.3"}, Platform{})
	if target.Blocked != "" {
		t.Fatalf("unexpected blocked: %s", target.Blocked)
	}
	if target.Install.NPM == nil || target.Install.NPM.Package != "@scope/pkg@1.2.3" {
		t.Fatalf("unexpected npm spec: %+v", target.Install.NPM)
	}
	if err := target.Validate(); err != nil {
		t.Fatalf("target invalid: %v", err)
	}
}

func TestBuildTargetBrew(t *testing.T) {
	install := InstallDesc{Driver: protocol.DriverBrew, Formula: "ripgrep", Command: "rg"}
	target := BuildTarget("ripgrep", install, VersionView{Version: "14.1.0"}, Platform{})
	if target.Blocked != "" {
		t.Fatalf("unexpected blocked: %s", target.Blocked)
	}
	if err := target.Validate(); err != nil {
		t.Fatalf("target invalid: %v", err)
	}
}
