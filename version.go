package main

import (
	"regexp"
	"strings"
)

var versionTokenRe = regexp.MustCompile(`\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?`)

// parseVersionOutput 从 `cmd --version` 一类输出里取第一个 semver 样式的 token。
func parseVersionOutput(out string) string {
	return versionTokenRe.FindString(out)
}

// compareVersion 比较两个 semver，a<b 返回 -1，相等 0，a>b 返回 1。
// 只支持数字段 + 可选预发布；不完整时按字典序兜底（不 panic）。
func compareVersion(a, b string) int {
	pa, oka := splitVersion(a)
	pb, okb := splitVersion(b)
	if !oka || !okb {
		return strings.Compare(a, b)
	}
	for i := 0; i < 3; i++ {
		if pa.nums[i] != pb.nums[i] {
			if pa.nums[i] < pb.nums[i] {
				return -1
			}
			return 1
		}
	}
	// 有预发布 < 无预发布（1.0.0-rc.1 < 1.0.0）
	if pa.pre == pb.pre {
		return 0
	}
	if pa.pre == "" {
		return 1
	}
	if pb.pre == "" {
		return -1
	}
	return strings.Compare(pa.pre, pb.pre)
}

type parsedVersion struct {
	nums [3]int
	pre  string
}

func splitVersion(v string) (parsedVersion, bool) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	var p parsedVersion
	if i := strings.IndexByte(v, '-'); i >= 0 {
		p.pre = v[i+1:]
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return parsedVersion{}, false
	}
	for i, s := range parts {
		n := 0
		if s == "" {
			return parsedVersion{}, false
		}
		for _, c := range s {
			if c < '0' || c > '9' {
				return parsedVersion{}, false
			}
			n = n*10 + int(c-'0')
		}
		p.nums[i] = n
	}
	return p, true
}
