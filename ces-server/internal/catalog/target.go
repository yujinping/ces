package catalog

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/yujinping/ces/internal/protocol"
)

var (
	sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	packageName   = regexp.MustCompile(`^(@[a-zA-Z0-9][a-zA-Z0-9._-]*/)?[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
)

// ValidSHA256 reports whether s is a lowercase hex sha256 digest.
func ValidSHA256(s string) bool { return sha256Pattern.MatchString(s) }

// ValidPackageName reports whether name is an npm package name without version.
func ValidPackageName(name string) bool { return packageName.MatchString(name) }

func validArtifactURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func validArgv(argv []string) bool {
	if len(argv) == 0 {
		return false
	}
	for _, arg := range argv {
		if strings.TrimSpace(arg) == "" || strings.ContainsRune(arg, 0) {
			return false
		}
	}
	return true
}

// BuildTarget turns a structured install description plus a version into the
// concrete payload sent to clients. Missing assets, missing checksums or an
// invalid install description produce a blocked target rather than an error so
// the rest of a machine's desired state is still delivered.
func BuildTarget(toolID string, install InstallDesc, version VersionView, platform Platform) protocol.ToolTarget {
	target := protocol.ToolTarget{Kind: "tool", ID: toolID, Version: version.Version}
	switch install.Driver {
	case protocol.DriverRelease:
		asset, ok := FindAsset(version.Assets, platform)
		if !ok {
			target.Blocked = fmt.Sprintf("no asset for %s/%s", platform.OS, platform.Arch)
			return target
		}
		if strings.TrimSpace(install.Command) == "" || strings.TrimSpace(install.Dir) == "" {
			target.Blocked = "invalid install description: release requires command and dir"
			return target
		}
		if !ValidSHA256(asset.SHA256) {
			target.Blocked = fmt.Sprintf("missing sha256 for %s/%s", platform.OS, platform.Arch)
			return target
		}
		if !validArtifactURL(asset.URL) {
			target.Blocked = fmt.Sprintf("invalid artifact url for %s/%s", platform.OS, platform.Arch)
			return target
		}
		entry := asset.Entry
		if entry == "" {
			entry = install.Entry
		}
		format := asset.Format
		if format == "" {
			format = install.Format
		}
		target.Install = protocol.InstallSpec{
			Driver: protocol.DriverRelease,
			Release: &protocol.ReleaseSpec{
				Artifact: protocol.Artifact{
					URL:    asset.URL,
					SHA256: asset.SHA256,
					Size:   asset.Size,
					Format: format,
					Entry:  entry,
				},
				Command: install.Command,
				Dir:     install.Dir,
			},
		}
		target.Verify = []string{install.Command, "--version"}
	case protocol.DriverNPM:
		if !ValidPackageName(install.Package) || strings.TrimSpace(install.Command) == "" {
			target.Blocked = "invalid install description: npm requires package and command"
			return target
		}
		pkg := install.Package + "@" + version.Version
		if _, ok := ParseSemver(version.Version); !ok {
			target.Blocked = "invalid npm version " + version.Version
			return target
		}
		target.Install = protocol.InstallSpec{
			Driver: protocol.DriverNPM,
			NPM:    &protocol.NPMSpec{Package: pkg, Command: install.Command},
		}
		target.Verify = []string{install.Command, "--version"}
	case protocol.DriverBrew:
		if strings.TrimSpace(install.Formula) == "" || strings.TrimSpace(install.Command) == "" {
			target.Blocked = "invalid install description: brew requires formula and command"
			return target
		}
		if _, ok := ParseSemver(version.Version); !ok {
			target.Blocked = "invalid brew version " + version.Version
			return target
		}
		target.Install = protocol.InstallSpec{
			Driver: protocol.DriverBrew,
			Brew:   &protocol.BrewSpec{Formula: install.Formula, Version: version.Version, Command: install.Command},
		}
		target.Verify = []string{install.Command, "--version"}
	case protocol.DriverSelf:
		if strings.TrimSpace(install.Command) == "" || !validArgv(install.Update) {
			target.Blocked = "invalid install description: self requires command and update argv"
			return target
		}
		target.Install = protocol.InstallSpec{
			Driver: protocol.DriverSelf,
			Self:   &protocol.SelfSpec{Command: install.Command, Update: append([]string(nil), install.Update...)},
		}
		target.Verify = []string{install.Command, "--version"}
	default:
		target.Blocked = "unsupported driver " + install.Driver
	}
	if target.Blocked == "" {
		if err := target.Validate(); err != nil {
			target.Blocked = "invalid target: " + err.Error()
			target.Install = protocol.InstallSpec{}
			target.Verify = nil
		}
	}
	return target
}

// FindAsset returns the asset registered for a platform.
func FindAsset(assets []AssetView, platform Platform) (AssetView, bool) {
	for _, asset := range assets {
		if asset.OS == platform.OS && asset.Arch == platform.Arch {
			return asset, true
		}
	}
	return AssetView{}, false
}

// VersionReady reports whether a version is complete enough to be handed to
// clients. It checks the version format, driver readiness, platform assets and
// sha256 checksums. When platforms is empty the version only needs at least one
// complete asset for release tools (for example before any machine checked in).
func VersionReady(install InstallDesc, version VersionView, platforms []Platform) (bool, string) {
	if _, ok := ParseSemver(version.Version); !ok {
		return false, "version is not semver: " + version.Version
	}
	switch install.Driver {
	case protocol.DriverRelease:
		if strings.TrimSpace(install.Command) == "" || strings.TrimSpace(install.Dir) == "" {
			return false, "release requires command and dir"
		}
		if len(platforms) == 0 {
			if len(version.Assets) == 0 {
				return false, "no platform assets"
			}
			for _, asset := range version.Assets {
				if !ValidSHA256(asset.SHA256) {
					return false, fmt.Sprintf("missing sha256 for %s/%s", asset.OS, asset.Arch)
				}
				if !validArtifactURL(asset.URL) {
					return false, fmt.Sprintf("invalid artifact url for %s/%s", asset.OS, asset.Arch)
				}
			}
			return true, ""
		}
		for _, platform := range platforms {
			target := BuildTarget("check", install, version, platform)
			if target.Blocked != "" {
				return false, target.Blocked
			}
		}
		return true, ""
	case protocol.DriverNPM:
		if !ValidPackageName(install.Package) {
			return false, "npm requires a valid package name"
		}
		if strings.TrimSpace(install.Command) == "" {
			return false, "npm requires command"
		}
		return true, ""
	case protocol.DriverBrew:
		if strings.TrimSpace(install.Formula) == "" || strings.TrimSpace(install.Command) == "" {
			return false, "brew requires formula and command"
		}
		return true, ""
	case protocol.DriverSelf:
		if strings.TrimSpace(install.Command) == "" || !validArgv(install.Update) {
			return false, "self requires command and update argv"
		}
		return true, ""
	default:
		return false, "unsupported driver " + install.Driver
	}
}

// PlatformSet deduplicates platforms preserving input order.
func PlatformSet(platforms []Platform) []Platform {
	seen := make(map[Platform]struct{}, len(platforms))
	out := make([]Platform, 0, len(platforms))
	for _, p := range platforms {
		if p.OS == "" || p.Arch == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}
