package discover

import (
	"net/netip"
	"testing"

	"github.com/yujinping/ces/ces-server/internal/catalog"
)

func parseAddr(t *testing.T, raw string) netip.Addr {
	t.Helper()
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		t.Fatalf("parse addr %q: %v", raw, err)
	}
	return addr
}

func catalogSourceGitHub() catalog.Source {
	return catalog.Source{Type: "github_release", Repo: "openai/codex", URL: "https://github.com/openai/codex"}
}

func catalogSourceDirect() catalog.Source {
	return catalog.Source{Type: "direct", URL: "https://downloads.example.com/tool-1.2.3-linux-amd64.tar.gz"}
}

func installRelease() catalog.InstallDesc {
	return catalog.InstallDesc{Driver: "release", Command: "codex", Dir: "/usr/local/bin"}
}
