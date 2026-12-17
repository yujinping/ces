package protocol

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestSyncResponseRejectsMissingStateID(t *testing.T) {
	t.Parallel()
	response := SyncResponse{APIVersion: APIVersion}
	if err := response.Validate(false); !errors.Is(err, ErrMissingStateID) {
		t.Fatalf("Validate(false) error = %v, want ErrMissingStateID", err)
	}
	if err := response.Validate(true); err != nil {
		t.Fatalf("Validate(true) error = %v", err)
	}
}

func TestReleaseTargetValidation(t *testing.T) {
	t.Parallel()
	valid := toolTarget(DriverRelease)
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid target: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*ToolTarget)
		want   error
	}{
		{"missing checksum", func(v *ToolTarget) { v.Install.Release.Artifact.SHA256 = "" }, ErrMissingChecksum},
		{"short checksum", func(v *ToolTarget) { v.Install.Release.Artifact.SHA256 = "abc" }, ErrInvalidChecksum},
		{"two drivers", func(v *ToolTarget) { v.Install.NPM = &NPMSpec{Package: "x@1.2.3", Command: "x"} }, ErrInvalidInstallSpec},
		{"unknown driver", func(v *ToolTarget) { v.Install.Driver = "shell" }, ErrUnsupportedDriver},
		{"empty verify token", func(v *ToolTarget) { v.Verify = []string{"tool", ""} }, ErrInvalidVerify},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			target := toolTarget(DriverRelease)
			tc.mutate(&target)
			if err := target.Validate(); !errors.Is(err, tc.want) {
				t.Fatalf("Validate() error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestNPMVersionMustBeExact(t *testing.T) {
	t.Parallel()
	target := ToolTarget{Kind: "tool", ID: "x", Version: "1.2.3", Install: InstallSpec{Driver: DriverNPM, NPM: &NPMSpec{Package: "x@^1.2.3", Command: "x"}}}
	if err := target.Validate(); !errors.Is(err, ErrInvalidInstallSpec) {
		t.Fatalf("Validate() error = %v, want ErrInvalidInstallSpec", err)
	}
}

func TestProtocolRoundTrip(t *testing.T) {
	t.Parallel()
	want := SyncRequest{APIVersion: APIVersion, DryRun: true, Machine: MachineInfo{InstallID: "id", OS: "darwin", Arch: "arm64"}}
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got SyncRequest
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.APIVersion != APIVersion || !got.DryRun || got.Machine.InstallID != "id" {
		t.Fatalf("round trip = %#v", got)
	}
}

func toolTarget(driver string) ToolTarget {
	target := ToolTarget{Kind: "tool", ID: "codex", Version: "1.2.3", Install: InstallSpec{Driver: driver}}
	switch driver {
	case DriverRelease:
		target.Install.Release = &ReleaseSpec{Artifact: Artifact{URL: "https://example.com/tool.tar.gz", SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", Size: 10, Format: "tar.gz"}, Command: "codex", Dir: "/usr/local/bin"}
	case DriverNPM:
		target.Install.NPM = &NPMSpec{Package: "codex@1.2.3", Command: "codex"}
	}
	return target
}
