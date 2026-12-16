package main

import (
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
