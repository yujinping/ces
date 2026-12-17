package discover

import (
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/yujinping/ces/ces-server/internal/catalog"
)

var (
	tagVersionRe  = regexp.MustCompile(`v?[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?`)
	fileVersionRe = regexp.MustCompile(`v?[0-9]+\.[0-9]+\.[0-9]+`)
	sha256HexRe   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	sha256LineRe  = regexp.MustCompile(`(?i)^sha256\s*\((.+)\)\s*=\s*([0-9a-f]{64})\s*$`)
)

// versionFromTag extracts a semver version (without a leading v) from an
// upstream tag such as "rust-v0.177.4".
func versionFromTag(tag string) (version string, ok bool) {
	m := tagVersionRe.FindString(tag)
	if m == "" {
		return "", false
	}
	return strings.TrimPrefix(m, "v"), true
}

// versionFromFilename extracts a plain x.y.z version from a filename without
// greedily consuming platform suffixes such as -linux-amd64.
func versionFromFilename(name string) (version string, ok bool) {
	m := fileVersionRe.FindString(name)
	if m == "" {
		return "", false
	}
	return strings.TrimPrefix(m, "v"), true
}

// deriveTagTemplate finds a stable tag template across tags. When all tags
// share the same prefix and suffix around their semver component the result
// looks like "rust-v$VERSION".
func deriveTagTemplate(tags []string) (template string, stable bool) {
	if len(tags) == 0 {
		return "", false
	}
	var prefix, suffix string
	seen := 0
	for _, tag := range tags {
		loc := tagVersionRe.FindStringIndex(tag)
		if loc == nil {
			continue
		}
		match := tag[loc[0]:loc[1]]
		pre := tag[:loc[0]]
		if strings.HasPrefix(match, "v") && len(match) > 1 && match[1] >= '0' && match[1] <= '9' {
			pre += "v"
			match = match[1:]
		}
		suf := tag[loc[1]:]
		if seen == 0 {
			prefix, suffix = pre, suf
		} else if pre != prefix || suf != suffix {
			return "", false
		}
		seen++
	}
	if seen == 0 {
		return "", false
	}
	return prefix + "$VERSION" + suffix, true
}

func isExcludedAsset(lower string) bool {
	if strings.HasSuffix(lower, ".txt") || strings.HasSuffix(lower, ".json") || strings.HasSuffix(lower, ".sig") ||
		strings.HasSuffix(lower, ".asc") || strings.HasSuffix(lower, ".sbom") || strings.HasSuffix(lower, ".pdb") ||
		strings.HasSuffix(lower, ".deb") || strings.HasSuffix(lower, ".rpm") || strings.HasSuffix(lower, ".dmg") ||
		strings.HasSuffix(lower, ".pkg") || strings.HasSuffix(lower, ".msi") || strings.HasSuffix(lower, ".sha256") ||
		strings.HasSuffix(lower, ".zst") || strings.HasSuffix(lower, ".tar.zst") || strings.Contains(lower, ".sigstore") {
		return true
	}
	for _, bad := range []string{"checksum", "sha256sum", "sha512", "sha256", "md5sum", "sbom", "symbols"} {
		if strings.Contains(lower, bad) {
			return true
		}
	}
	if strings.HasPrefix(lower, "source") || strings.Contains(lower, "src.tar") {
		return true
	}
	return false
}

// classifyAsset maps an asset filename to os/arch when unambiguous.
func classifyAsset(name string) (osName, arch string, ok bool) {
	lower := strings.ToLower(name)
	if isExcludedAsset(lower) {
		return "", "", false
	}
	switch {
	case strings.Contains(lower, "darwin"), strings.Contains(lower, "macos"), strings.Contains(lower, "osx"):
		osName = "darwin"
	case strings.Contains(lower, "linux"):
		osName = "linux"
	case strings.Contains(lower, "windows"), strings.Contains(lower, "win64"), strings.Contains(lower, "win32"), strings.Contains(lower, "pc-windows"):
		osName = "windows"
	default:
		return "", "", false
	}
	switch {
	case strings.Contains(lower, "aarch64"), strings.Contains(lower, "arm64"), strings.Contains(lower, "armv8"):
		arch = "arm64"
	case strings.Contains(lower, "x86_64"), strings.Contains(lower, "amd64"), strings.Contains(lower, "x64"):
		arch = "amd64"
	default:
		return "", "", false
	}
	return osName, arch, true
}

var assetPlatformTokens = map[string]struct{}{
	"aarch64": {}, "arm64": {}, "armv8": {}, "x86": {}, "64": {}, "amd64": {}, "x64": {},
	"apple": {}, "darwin": {}, "macos": {}, "osx": {}, "linux": {}, "unknown": {}, "musl": {},
	"gnu": {}, "windows": {}, "win64": {}, "win32": {}, "pc": {}, "msvc": {}, "intel": {}, "silicon": {},
}

var assetHelperTerms = []string{
	"app-server", "code-mode-host", "responses-api-proxy", "command-runner", "windows-sandbox",
	"sandbox", "helper", "proxy", "runner", "server", "daemon", "debug", "symbols", "npm", "package", "sdk", "lsp", "mcp", "updater",
}

func normalizedAssetName(name string) string {
	lower := strings.ToLower(name)
	for {
		stripped := false
		for _, ext := range []string{".tar.gz", ".tar.xz", ".tgz", ".zip", ".exe"} {
			if strings.HasSuffix(lower, ext) {
				lower = strings.TrimSuffix(lower, ext)
				stripped = true
				break
			}
		}
		if !stripped {
			break
		}
	}
	lower = fileVersionRe.ReplaceAllString(lower, "-")
	parts := strings.FieldsFunc(lower, func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9')
	})
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		if _, platformPart := assetPlatformTokens[part]; platformPart {
			continue
		}
		if part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, "-")
}

func normalizedCommand(command string) string {
	command = strings.TrimSpace(strings.ToLower(command))
	if command == "" {
		return ""
	}
	return strings.Join(strings.FieldsFunc(command, func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9')
	}), "-")
}

func helperAssetPenalty(stem, command string) int {
	extra := stem
	if command != "" {
		if stem == command {
			return 0
		}
		if strings.HasPrefix(stem, command+"-") {
			extra = strings.TrimPrefix(stem, command+"-")
		}
	}
	penalty := 0
	for _, term := range assetHelperTerms {
		if strings.Contains(extra, term) {
			penalty += 250
		}
	}
	return penalty
}

func assetScore(name, command, osName string) int {
	stem := normalizedAssetName(name)
	cmd := normalizedCommand(command)
	score := 0
	if cmd != "" {
		switch {
		case stem == cmd:
			score += 1000
		case strings.HasPrefix(stem, cmd+"-"):
			score += 500 - 40*strings.Count(strings.TrimPrefix(stem, cmd+"-"), "-")
		case strings.Contains(stem, cmd):
			score += 100
		default:
			score -= 300
		}
	}
	score -= helperAssetPenalty(stem, cmd)
	switch formatOf(name) {
	case "zip":
		if osName == "windows" {
			score += 200
		} else {
			score += 40
		}
	case "tar.gz":
		if osName == "windows" {
			score += 120
		} else {
			score += 200
		}
	case "tgz":
		score += 160
	case "tar.xz":
		score += 140
	case "binary":
		if osName == "windows" {
			score += 100
		} else {
			score += 20
		}
	}
	return score
}

// formatOf maps a filename to the declarative artifact format used by clients.
func formatOf(filename string) string {
	lower := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(lower, ".tar.gz"):
		return "tar.gz"
	case strings.HasSuffix(lower, ".tgz"):
		return "tgz"
	case strings.HasSuffix(lower, ".tar.xz"):
		return "tar.xz"
	case strings.HasSuffix(lower, ".zip"):
		return "zip"
	default:
		return "binary"
	}
}

// deriveAssetTemplate replaces the version and platform triple in an asset
// filename with $VERSION and $TRIPLE placeholders.
func deriveAssetTemplate(name, version string) string {
	return catalog.AssetTemplate(name, version)
}

func stripArchiveExt(name string) string {
	lower := strings.ToLower(name)
	for _, ext := range []string{".tar.gz", ".tar.xz", ".tgz", ".zip"} {
		if strings.HasSuffix(lower, ext) {
			return name[:len(name)-len(ext)]
		}
	}
	return name
}

// parseChecksumFile parses common sha256sum formats.
func parseChecksumFile(data []byte) map[string]string {
	out := make(map[string]string)
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if m := sha256LineRe.FindStringSubmatch(line); m != nil {
			out[filepath.Base(strings.TrimSpace(m[1]))] = strings.ToLower(m[2])
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sum := strings.ToLower(fields[0])
		if !sha256HexRe.MatchString(sum) {
			continue
		}
		name := strings.TrimPrefix(fields[len(fields)-1], "*")
		name = strings.TrimPrefix(name, "./")
		out[filepath.Base(name)] = sum
	}
	return out
}

func validSHA256(s string) bool { return sha256HexRe.MatchString(s) }

// catalogueAssets groups assets by os/arch and deterministically selects one
// candidate per platform. A top-score tie is surfaced as a warning, not as a
// blocker; an admin can override the selection later in tool details.
func catalogueAssets(assets []Asset, command, version string, preferences map[string]string) ([]assetPick, []string, bool) {
	byPlatform := map[string][]Asset{}
	var order []string
	for _, a := range assets {
		osName, arch, ok := classifyAsset(a.Filename)
		if !ok {
			osName, arch, ok = a.OS, a.Arch, a.OS != "" && a.Arch != ""
		}
		if !ok {
			continue
		}
		key := osName + "/" + arch
		if _, exists := byPlatform[key]; !exists {
			order = append(order, key)
		}
		a.OS, a.Arch = osName, arch
		byPlatform[key] = append(byPlatform[key], a)
	}
	sort.Strings(order)
	picks := make([]assetPick, 0, len(order))
	var warnings []string
	ambiguous := false
	for _, key := range order {
		cands := append([]Asset(nil), byPlatform[key]...)
		osName, _ := splitPlatformKey(key)
		scores := make(map[string]int, len(cands))
		for _, candidate := range cands {
			scores[candidate.URL+candidate.Filename] = assetScore(candidate.Filename, command, osName)
		}
		sort.SliceStable(cands, func(i, j int) bool {
			si := scores[cands[i].URL+cands[i].Filename]
			sj := scores[cands[j].URL+cands[j].Filename]
			if si != sj {
				return si > sj
			}
			if cands[i].Filename != cands[j].Filename {
				return cands[i].Filename < cands[j].Filename
			}
			return cands[i].URL < cands[j].URL
		})
		if len(cands) == 0 {
			continue
		}

		best := cands[0]
		topScore := scores[best.URL+best.Filename]
		var top []Asset
		for _, candidate := range cands {
			if scores[candidate.URL+candidate.Filename] == topScore {
				top = append(top, candidate)
			}
		}
		platformAmbiguous := len(top) > 1
		if preference := strings.TrimSpace(preferences[key]); preference != "" {
			var matched []Asset
			for _, candidate := range cands {
				if strings.EqualFold(deriveAssetTemplate(candidate.Filename, version), preference) {
					matched = append(matched, candidate)
				}
			}
			if len(matched) > 0 {
				best = matched[0]
				top = matched
				platformAmbiguous = false
			} else {
				warnings = append(warnings, "preferred asset template "+preference+" did not match "+key+", using automatic selection")
			}
		}

		for i := range cands {
			cands[i].NeedsChoice = platformAmbiguous
		}
		best.NeedsChoice = platformAmbiguous
		pick := assetPick{OS: best.OS, Arch: best.Arch, Best: best, Candidates: cands, Ambiguous: platformAmbiguous}
		if platformAmbiguous {
			ambiguous = true
			names := make([]string, 0, len(top))
			for _, candidate := range top {
				names = append(names, candidate.Filename)
			}
			warnings = append(warnings, "multiple asset candidates for "+key+"; selected "+best.Filename+" ("+strings.Join(names, ", ")+")")
		}
		picks = append(picks, pick)
	}
	return picks, warnings, ambiguous
}

func splitPlatformKey(key string) (string, string) {
	parts := strings.SplitN(key, "/", 2)
	if len(parts) != 2 {
		return "", ""
	}
	return parts[0], parts[1]
}

func sameAsset(a, b Asset) bool {
	if a.URL != "" || b.URL != "" {
		return a.OS == b.OS && a.Arch == b.Arch && a.URL == b.URL
	}
	return a.OS == b.OS && a.Arch == b.Arch && a.Filename == b.Filename
}

func draftAssetsFromPicks(picks []assetPick) []DraftAsset {
	candidates := assetCandidatesFromPicks(picks)
	out := make([]DraftAsset, 0, len(candidates))
	counts := map[string]int{}
	add := func(a Asset, selected bool) {
		base := a.OS + "-" + a.Arch
		if base == "-" {
			base = "asset"
		}
		counts[base]++
		id := base
		if counts[base] > 1 {
			id = base + "-" + strconv.Itoa(counts[base])
		}
		platform := ""
		if a.OS != "" && a.Arch != "" {
			platform = a.OS + "/" + a.Arch
		}
		out = append(out, DraftAsset{
			ID: id, Platform: platform, Filename: a.Filename, URL: a.URL,
			SHA256: a.SHA256, Selected: selected, NeedsChoice: a.NeedsChoice,
		})
	}
	selected := map[string]Asset{}
	for _, p := range picks {
		selected[p.OS+"/"+p.Arch] = p.Best
	}
	for _, candidate := range candidates {
		best, ok := selected[candidate.OS+"/"+candidate.Arch]
		add(candidate, ok && sameAsset(candidate, best))
	}
	return out
}

func assetCandidatesFromPicks(picks []assetPick) []Asset {
	out := make([]Asset, 0)
	for _, p := range picks {
		out = append(out, p.Candidates...)
	}
	return out
}

func releaseAssetsFromPicks(picks []assetPick) []Asset {
	out := make([]Asset, 0, len(picks))
	for _, p := range picks {
		out = append(out, p.Best)
	}
	return out
}

func firstAssetTemplate(picks []assetPick, version string) string {
	if len(picks) == 0 {
		return ""
	}
	filename := picks[0].Best.Filename
	tmpl := deriveAssetTemplate(filename, version)
	if tmpl == filename {
		return ""
	}
	return tmpl
}
