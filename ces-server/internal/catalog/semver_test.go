package catalog

import "testing"

func TestParseAndCompareSemver(t *testing.T) {
	if _, ok := ParseSemver("v1.2.3"); !ok {
		t.Fatal("expected v1.2.3 to parse")
	}
	if _, ok := ParseSemver("rust-v1.2.3"); ok {
		t.Fatal("expected non-semver to fail")
	}
	if CompareSemver("1.2.3", "1.10.0") >= 0 {
		t.Fatal("1.2.3 should be lower than 1.10.0")
	}
	if CompareSemver("1.2.3", "1.2.3") != 0 {
		t.Fatal("equal versions should compare equal")
	}
	if CompareSemver("1.2.3", "1.2.3-beta.1") <= 0 {
		t.Fatal("stable should sort above prerelease")
	}
}

func TestLatestVersionSkipsPrerelease(t *testing.T) {
	versions := []string{"1.0.0", "1.1.0-beta.1", "1.2.0"}
	if got, _ := LatestVersion(versions, false); got != "1.2.0" {
		t.Fatalf("got %q", got)
	}
	if got, _ := LatestVersion(versions, true); got != "1.2.0" {
		t.Fatalf("got %q", got)
	}
	if got, _ := LatestVersion([]string{"1.0.0", "2.0.0-rc.1"}, false); got != "1.0.0" {
		t.Fatalf("got %q", got)
	}
	if got, _ := LatestVersion([]string{"1.0.0", "2.0.0-rc.1"}, true); got != "2.0.0-rc.1" {
		t.Fatalf("got %q", got)
	}
}
