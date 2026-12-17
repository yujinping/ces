package main

import (
	"os"
	"strings"
	"testing"
)

func TestUsageUsesCesCommandName(t *testing.T) {
	for _, want := range []string{"ces init", "ces add", "ces update", "ces sync", "ces tool", "ces self"} {
		if !strings.Contains(usageText, want) {
			t.Fatalf("usageText 缺少 %q", want)
		}
	}
	if strings.Contains(usageText, "skills init") || strings.Contains(usageText, "skills sync") {
		t.Fatalf("usageText 仍出现旧命令名 skills")
	}
	for _, keep := range []string{"skills.lock.d/", "tools.lock.d/", ".skills-manifest.json"} {
		if !strings.Contains(usageText, keep) {
			t.Fatalf("数据契约 %q 不应被改名", keep)
		}
	}
}

func TestReleasePipelineUsesCes(t *testing.T) {
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("读 %s 失败: %v", path, err)
		}
		return string(b)
	}
	cases := []struct{ file, want string }{
		{"go.mod", "module github.com/yujinping/ces"},
		{"Makefile", "BIN := bin/ces"},
		{"Makefile", "BIN_DIR ?= /usr/local/bin"},
		{"Makefile", "dist/ces-"},
		{"install.sh", `REPO="yujinping/ces"`},
		{"install.sh", `asset="ces-$os-$arch"`},
		{"install.sh", `mv "$tmp" "$BIN_DIR/ces"`},
		{"install.sh", `BIN_DIR="${BIN_DIR:-/usr/local/bin}"`},
		{".github/workflows/release.yml", `out="ces-`},
		{"e2e.sh", "/bin/ces"},
		{"e2e.sh", "CES_CACHE"},
		{"e2e.sh", ".config/ces"},
	}
	for _, c := range cases {
		if !strings.Contains(read(c.file), c.want) {
			t.Fatalf("%s 缺少 %q", c.file, c.want)
		}
	}
}
