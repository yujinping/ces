package main

import (
	"runtime"
	"strings"
)

// 平台键统一用 GOOS-GOARCH（darwin-amd64、linux-arm64），与 tools/<id>.json 的 artifacts 键一致。
func platformKey(goos, goarch string) string {
	return goos + "-" + goarch
}

func currentPlatform() string {
	return platformKey(runtime.GOOS, runtime.GOARCH)
}

// triples 是常见目标三元组；资产名模板里的 $TRIPLE 用。
var triples = map[string]string{
	"darwin-amd64":  "x86_64-apple-darwin",
	"darwin-arm64":  "aarch64-apple-darwin",
	"linux-amd64":   "x86_64-unknown-linux-gnu",
	"linux-arm64":   "aarch64-unknown-linux-gnu",
	"linux-arm":     "armv7-unknown-linux-gnueabihf",
	"windows-amd64": "x86_64-pc-windows-msvc",
	"windows-arm64": "aarch64-pc-windows-msvc",
}

// expandTemplate 展开资产名/标签模板里的 $VERSION/$OS/$ARCH/$TRIPLE。
// 未定义的键保持原样，避免把上游模板吃掉。
func expandTemplate(tpl string, vars map[string]string) string {
	pairs := make([]string, 0, len(vars)*2)
	for k, v := range vars {
		pairs = append(pairs, "$"+k, v)
	}
	return strings.NewReplacer(pairs...).Replace(tpl)
}

// templateVars 构造模板变量。version 不带前导 v（tag 模板自己带）。
func templateVars(version, platform string) map[string]string {
	vars := map[string]string{
		"VERSION": version,
		"OS":      "",
		"ARCH":    "",
		"TRIPLE":  "",
	}
	if i := strings.Index(platform, "-"); i > 0 {
		vars["OS"] = platform[:i]
		vars["ARCH"] = platform[i+1:]
	}
	if triple, ok := triples[platform]; ok {
		vars["TRIPLE"] = triple
	}
	return vars
}
