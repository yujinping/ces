package catalog

import (
	"testing"

	"github.com/yujinping/ces/internal/protocol"
)

func releaseInstall() InstallDesc {
	return InstallDesc{Driver: protocol.DriverRelease, Command: "codex", Dir: "/usr/local/bin"}
}

func codexVersion(version string, sha string) VersionView {
	return VersionView{
		Version: version,
		Assets: []AssetView{
			{OS: "darwin", Arch: "arm64", URL: "https://example.com/codex.tar.gz", SHA256: sha, Format: "tar.gz", Entry: "codex", Size: 10},
		},
	}
}

const goodSHA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestBuildTargetRelease(t *testing.T) {
	target := BuildTarget("codex", releaseInstall(), codexVersion("0.177.4", goodSHA), Platform{OS: "darwin", Arch: "arm64"})
	if target.Blocked != "" {
		t.Fatalf("unexpected blocked: %s", target.Blocked)
	}
	if err := target.Validate(); err != nil {
		t.Fatalf("target invalid: %v", err)
	}
	if target.Install.Release == nil || target.Install.Release.Artifact.SHA256 != goodSHA {
		t.Fatalf("unexpected target: %+v", target)
	}
}

func TestBuildTargetMissingAssetIsBlocked(t *testing.T) {
	target := BuildTarget("codex", releaseInstall(), codexVersion("0.177.4", goodSHA), Platform{OS: "linux", Arch: "amd64"})
	if target.Blocked == "" {
		t.Fatal("expected blocked target for missing platform asset")
	}
}

func TestBuildTargetMissingSHAIsBlocked(t *testing.T) {
	target := BuildTarget("codex", releaseInstall(), codexVersion("0.177.4", ""), Platform{OS: "darwin", Arch: "arm64"})
	if target.Blocked == "" {
		t.Fatal("expected blocked target for missing sha256")
	}
}

func TestVersionReadyChecksAllTargetPlatforms(t *testing.T) {
	install := releaseInstall()
	version := codexVersion("0.177.4", goodSHA)
	ready, reason := VersionReady(install, version, []Platform{{OS: "darwin", Arch: "arm64"}})
	if !ready {
		t.Fatalf("expected ready, got %q", reason)
	}
	ready, reason = VersionReady(install, version, []Platform{{OS: "darwin", Arch: "arm64"}, {OS: "linux", Arch: "amd64"}})
	if ready || reason == "" {
		t.Fatalf("expected blocked for missing linux asset, got ready=%v reason=%q", ready, reason)
	}
}

func TestVersionReadyRejectsBadDriverAndVersion(t *testing.T) {
	if ready, _ := VersionReady(InstallDesc{Driver: "script"}, codexVersion("1.0.0", goodSHA), nil); ready {
		t.Fatal("unknown driver must not be ready")
	}
	if ready, _ := VersionReady(releaseInstall(), codexVersion("nightly", goodSHA), nil); ready {
		t.Fatal("non-semver version must not be ready")
	}
}

func TestDecidePromotion(t *testing.T) {
	install := releaseInstall()
	platforms := []Platform{{OS: "darwin", Arch: "arm64"}}
	versions := []VersionView{
		codexVersion("0.176.0", goodSHA),
		codexVersion("0.177.4", goodSHA),
	}

	d := DecidePromotion(TrackLatest, ChannelStable, "0.176.0", versions, install, platforms)
	if !d.Promote || d.Candidate != "0.177.4" {
		t.Fatalf("expected promotion, got %+v", d)
	}

	d = DecidePromotion(TrackPinned, ChannelStable, "0.176.0", versions, install, platforms)
	if d.Promote {
		t.Fatalf("pinned tool must not promote: %+v", d)
	}

	d = DecidePromotion(TrackLatest, ChannelStable, "0.176.0", versions, install, []Platform{{OS: "linux", Arch: "amd64"}})
	if d.Promote || d.BlockedReason == "" {
		t.Fatalf("expected blocked promotion, got %+v", d)
	}

	noSHA := codexVersion("0.178.0", "")
	d = DecidePromotion(TrackLatest, ChannelStable, "0.177.4", append(versions, noSHA), install, platforms)
	if d.Promote || d.BlockedReason == "" {
		t.Fatalf("expected blocked promotion on missing sha, got %+v", d)
	}

	d = DecidePromotion(TrackLatest, ChannelStable, "0.177.4", versions, install, platforms)
	if d.Promote || d.BlockedReason != "" {
		t.Fatalf("no change when already at latest: %+v", d)
	}
}
