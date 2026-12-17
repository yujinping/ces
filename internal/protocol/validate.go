package protocol

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

var (
	ErrInvalidVersion     = errors.New("invalid protocol version")
	ErrMissingStateID     = errors.New("missing state_id")
	ErrMissingChecksum    = errors.New("missing sha256")
	ErrInvalidChecksum    = errors.New("invalid sha256")
	ErrUnsupportedDriver  = errors.New("unsupported driver")
	ErrInvalidInstallSpec = errors.New("invalid install spec")
	ErrInvalidVerify      = errors.New("invalid verify argv")
	ErrInvalidReport      = errors.New("invalid sync report")
	ErrInvalidTarget      = errors.New("invalid tool target")
)

var (
	sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	exactVersion  = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+([+-][0-9A-Za-z.-]+)?$`)
)

func (r SyncRequest) Validate() error {
	if r.APIVersion != APIVersion {
		return fmt.Errorf("%w: got %d", ErrInvalidVersion, r.APIVersion)
	}
	if strings.TrimSpace(r.Machine.InstallID) == "" && !r.DryRun {
		return fmt.Errorf("%w: machine install_id", ErrInvalidTarget)
	}
	if strings.TrimSpace(r.Machine.OS) == "" || strings.TrimSpace(r.Machine.Arch) == "" {
		return fmt.Errorf("%w: machine os/arch", ErrInvalidTarget)
	}
	for _, item := range r.Inventory {
		if strings.TrimSpace(item.Kind) == "" || strings.TrimSpace(item.ID) == "" {
			return fmt.Errorf("%w: inventory item", ErrInvalidTarget)
		}
	}
	return nil
}

func (r SyncResponse) Validate(dryRun bool) error {
	if r.APIVersion != APIVersion {
		return fmt.Errorf("%w: got %d", ErrInvalidVersion, r.APIVersion)
	}
	if !dryRun && strings.TrimSpace(r.StateID) == "" {
		return ErrMissingStateID
	}
	for i := range r.Tools {
		if err := r.Tools[i].Validate(); err != nil {
			return fmt.Errorf("tools[%d]: %w", i, err)
		}
	}
	if r.ClientUpdate != nil {
		if err := validateArtifact(r.ClientUpdate.Artifact); err != nil {
			return fmt.Errorf("client_update: %w", err)
		}
		if strings.TrimSpace(r.ClientUpdate.Version) == "" {
			return fmt.Errorf("%w: client_update version", ErrInvalidTarget)
		}
	}
	return nil
}

func (t ToolTarget) Validate() error {
	if strings.TrimSpace(t.Kind) == "" || strings.TrimSpace(t.ID) == "" || strings.TrimSpace(t.Version) == "" {
		return fmt.Errorf("%w: kind/id/version", ErrInvalidTarget)
	}
	if t.Blocked != "" {
		return nil
	}
	install := t.Install
	driverErr := validateDriver(install)
	if driverErr != nil {
		return driverErr
	}
	if len(t.Verify) > 0 {
		for _, arg := range t.Verify {
			if strings.TrimSpace(arg) == "" || strings.ContainsRune(arg, 0) {
				return ErrInvalidVerify
			}
		}
	}
	return nil
}

func validateDriver(install InstallSpec) error {
	set := 0
	if install.Release != nil {
		set++
	}
	if install.NPM != nil {
		set++
	}
	if install.Brew != nil {
		set++
	}
	if install.Self != nil {
		set++
	}
	if set != 1 {
		return ErrInvalidInstallSpec
	}
	switch install.Driver {
	case DriverRelease:
		if install.Release == nil || install.Release.Command == "" || install.Release.Dir == "" {
			return ErrInvalidInstallSpec
		}
		return validateArtifact(install.Release.Artifact)
	case DriverNPM:
		if install.NPM == nil || install.NPM.Command == "" || !isExactPackage(install.NPM.Package) {
			return ErrInvalidInstallSpec
		}
	case DriverBrew:
		if install.Brew == nil || install.Brew.Formula == "" || install.Brew.Version == "" || install.Brew.Command == "" {
			return ErrInvalidInstallSpec
		}
	case DriverSelf:
		if install.Self == nil || install.Self.Command == "" || len(install.Self.Update) == 0 || !validArgv(install.Self.Update) {
			return ErrInvalidInstallSpec
		}
	default:
		return ErrUnsupportedDriver
	}
	return nil
}

func validateArtifact(a Artifact) error {
	if a.SHA256 == "" {
		return ErrMissingChecksum
	}
	if !sha256Pattern.MatchString(a.SHA256) {
		return ErrInvalidChecksum
	}
	u, err := url.Parse(a.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%w: artifact url", ErrInvalidInstallSpec)
	}
	if a.Size < 0 {
		return fmt.Errorf("%w: artifact size", ErrInvalidInstallSpec)
	}
	return nil
}

func (r SyncReportRequest) Validate() error {
	if r.APIVersion != APIVersion {
		return fmt.Errorf("%w: got %d", ErrInvalidVersion, r.APIVersion)
	}
	if strings.TrimSpace(r.StateID) == "" {
		return ErrMissingStateID
	}
	if len(r.Results) == 0 {
		return fmt.Errorf("%w: no results", ErrInvalidReport)
	}
	seen := make(map[string]struct{}, len(r.Results))
	for _, result := range r.Results {
		if result.Surface != "tool" && result.Surface != "client" {
			return fmt.Errorf("%w: surface", ErrInvalidReport)
		}
		if result.Kind == "" || result.ID == "" || result.Action == "" {
			return fmt.Errorf("%w: result identity", ErrInvalidReport)
		}
		if result.Status != "ok" && result.Status != "failed" && result.Status != "blocked" {
			return fmt.Errorf("%w: status", ErrInvalidReport)
		}
		key := result.Surface + "\x00" + result.Kind + "\x00" + result.ID
		if _, ok := seen[key]; ok {
			return fmt.Errorf("%w: duplicate result", ErrInvalidReport)
		}
		seen[key] = struct{}{}
	}
	return nil
}

func isExactPackage(spec string) bool {
	at := strings.LastIndex(spec, "@")
	if at <= 0 || at == len(spec)-1 {
		return false
	}
	name, version := spec[:at], spec[at+1:]
	return name != "" && !strings.HasPrefix(name, "@") && exactVersion.MatchString(version) ||
		strings.HasPrefix(name, "@") && strings.Contains(strings.TrimPrefix(name, "@"), "/") && exactVersion.MatchString(version)
}

func validArgv(argv []string) bool {
	for _, arg := range argv {
		if strings.TrimSpace(arg) == "" || strings.ContainsRune(arg, 0) {
			return false
		}
	}
	return len(argv) > 0
}
