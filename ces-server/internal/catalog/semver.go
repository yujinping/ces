package catalog

import (
	"regexp"
	"strconv"
	"strings"
)

var semverPattern = regexp.MustCompile(`^v?([0-9]+)\.([0-9]+)\.([0-9]+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$`)

type Semver struct {
	Major int
	Minor int
	Patch int
	Pre   string
}

// ParseSemver accepts an optional leading "v" and an optional prerelease suffix.
func ParseSemver(raw string) (Semver, bool) {
	m := semverPattern.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return Semver{}, false
	}
	major, err1 := strconv.Atoi(m[1])
	minor, err2 := strconv.Atoi(m[2])
	patch, err3 := strconv.Atoi(m[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return Semver{}, false
	}
	return Semver{Major: major, Minor: minor, Patch: patch, Pre: m[4]}, true
}

func (v Semver) IsPrerelease() bool { return v.Pre != "" }

// CompareSemver returns -1 when a < b, 0 when equal and 1 when a > b.
// Unparseable versions sort below every parseable version.
func CompareSemver(a, b string) int {
	va, oka := ParseSemver(a)
	vb, okb := ParseSemver(b)
	switch {
	case !oka && !okb:
		return 0
	case !oka:
		return -1
	case !okb:
		return 1
	}
	if c := compareInt(va.Major, vb.Major); c != 0 {
		return c
	}
	if c := compareInt(va.Minor, vb.Minor); c != 0 {
		return c
	}
	if c := compareInt(va.Patch, vb.Patch); c != 0 {
		return c
	}
	switch {
	case va.Pre == "" && vb.Pre == "":
		return 0
	case va.Pre == "":
		return 1
	case vb.Pre == "":
		return -1
	case va.Pre == vb.Pre:
		return 0
	case va.Pre < vb.Pre:
		return -1
	default:
		return 1
	}
}

func compareInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// IsPrerelease reports whether raw is a parseable prerelease version.
func IsPrerelease(raw string) bool {
	v, ok := ParseSemver(raw)
	return ok && v.IsPrerelease()
}

// LatestVersion returns the highest version satisfying allowPrerelease.
func LatestVersion(versions []string, allowPrerelease bool) (string, bool) {
	best := ""
	found := false
	for _, raw := range versions {
		v, ok := ParseSemver(raw)
		if !ok {
			continue
		}
		if v.IsPrerelease() && !allowPrerelease {
			continue
		}
		if !found || CompareSemver(raw, best) > 0 {
			best = raw
			found = true
		}
	}
	return best, found
}
