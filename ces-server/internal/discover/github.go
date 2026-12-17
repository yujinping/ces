package discover

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/yujinping/ces/ces-server/internal/catalog"
)

type ghAsset struct {
	Name               string
	BrowserDownloadURL string
	Size               int64
	Digest             string
}

type ghRelease struct {
	TagName    string
	Name       string
	HTMLURL    string
	Prerelease bool
	Assets     []ghAsset
}

type githubSelection struct {
	release        ghRelease
	version        string
	picks          []assetPick
	assets         []Asset
	candidates     []Asset
	draftAssets    []DraftAsset
	warnings       []string
	ambiguous      bool
	checksumSource string
	needsSHA       bool
	tagTemplate    string
	tagStable      bool
}

var (
	githubHrefRE      = regexp.MustCompile(`href="([^"]+)"`)
	githubAssetLinkRE = regexp.MustCompile(`(?i)<a\b[^>]*\bhref="([^"]*/releases/download/[^"]+)"[^>]*>`)
	githubDigestRE    = regexp.MustCompile(`value="sha256:([0-9a-fA-F]{64})"`)
)

func (d *Discoverer) githubBase() string {
	return strings.TrimRight(d.opts.GitHubWeb, "/")
}

// githubReleases reads only public github.com release HTML. It deliberately
// does not call api.github.com, which is unavailable on networks that expose
// GitHub through HTML proxies and can resolve to synthetic addresses.
func (d *Discoverer) githubReleases(ctx context.Context, repo string) ([]ghRelease, error) {
	endpoint := d.githubBase() + "/" + repo + "/releases"
	resp, err := d.fetch.Get(ctx, endpoint, d.opts.MaxBytes)
	if err != nil {
		return nil, err
	}
	if resp.Status != http.StatusOK {
		return nil, fmt.Errorf("github: %s returned status %d", endpoint, resp.Status)
	}

	prefix := "/" + repo + "/releases/tag/"
	seen := map[string]struct{}{}
	out := make([]ghRelease, 0)
	for _, match := range githubHrefRE.FindAllSubmatch(resp.Body, -1) {
		rawHref := html.UnescapeString(string(match[1]))
		parsed, err := url.Parse(rawHref)
		if err != nil {
			continue
		}
		idx := strings.Index(parsed.Path, prefix)
		if idx < 0 {
			continue
		}
		encodedTag := strings.Trim(strings.TrimSpace(parsed.Path[idx+len(prefix):]), "/")
		tag, err := url.PathUnescape(encodedTag)
		if err != nil || tag == "" {
			continue
		}
		version, ok := versionFromTag(tag)
		if !ok {
			continue
		}
		if _, exists := seen[tag]; exists {
			continue
		}
		seen[tag] = struct{}{}
		out = append(out, ghRelease{
			TagName:    tag,
			HTMLURL:    d.githubBase() + "/" + repo + "/releases/tag/" + url.PathEscape(tag),
			Prerelease: catalog.IsPrerelease(version),
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("github: no releases with semver tags in %s", repo)
	}
	return out, nil
}

func (d *Discoverer) githubAssets(ctx context.Context, repo, tag string) ([]ghAsset, error) {
	endpoint := d.githubBase() + "/" + repo + "/releases/expanded_assets/" + url.PathEscape(tag)
	resp, err := d.fetch.Get(ctx, endpoint, d.opts.MaxBytes)
	if err != nil {
		return nil, err
	}
	if resp.Status != http.StatusOK {
		return nil, fmt.Errorf("github: %s returned status %d", endpoint, resp.Status)
	}
	matches := githubAssetLinkRE.FindAllSubmatchIndex(resp.Body, -1)
	assets := make([]ghAsset, 0, len(matches))
	seen := map[string]struct{}{}
	for i, match := range matches {
		rawLink := html.UnescapeString(string(resp.Body[match[2]:match[3]]))
		link, err := url.Parse(rawLink)
		if err != nil {
			continue
		}
		base, _ := url.Parse(d.githubBase() + "/")
		absolute := base.ResolveReference(link).String()
		parsed, err := url.Parse(absolute)
		if err != nil {
			continue
		}
		name := path.Base(parsed.Path)
		if name == "" || name == "." || name == "/" {
			continue
		}
		if _, exists := seen[name]; exists {
			continue
		}
		seen[name] = struct{}{}

		segmentEnd := len(resp.Body)
		if i+1 < len(matches) {
			segmentEnd = matches[i+1][0]
		}
		segment := resp.Body[match[1]:segmentEnd]
		digest := ""
		if digestMatch := githubDigestRE.FindSubmatch(segment); digestMatch != nil {
			digest = "sha256:" + strings.ToLower(string(digestMatch[1]))
		}
		assets = append(assets, ghAsset{Name: name, BrowserDownloadURL: absolute, Digest: digest})
	}
	return assets, nil
}

func (d *Discoverer) githubSelect(ctx context.Context, repo, commandHint, channel string, preferences map[string]string) (*githubSelection, error) {
	releases, err := d.githubReleases(ctx, repo)
	if err != nil {
		return nil, err
	}
	type tagged struct {
		rel     ghRelease
		version string
	}
	taggedReleases := make([]tagged, 0, len(releases))
	for _, rel := range releases {
		v, ok := versionFromTag(rel.TagName)
		if !ok {
			continue
		}
		taggedReleases = append(taggedReleases, tagged{rel: rel, version: v})
	}
	if len(taggedReleases) == 0 {
		return nil, fmt.Errorf("github: no releases with semver tags in %s", repo)
	}
	sort.SliceStable(taggedReleases, func(i, j int) bool {
		return catalog.CompareSemver(taggedReleases[i].version, taggedReleases[j].version) > 0
	})
	tags := make([]string, 0, 5)
	for i := 0; i < len(taggedReleases) && i < 5; i++ {
		tags = append(tags, taggedReleases[i].rel.TagName)
	}
	tagTemplate, tagStable := deriveTagTemplate(tags)

	var picked *tagged
	for i := range taggedReleases {
		cand := taggedReleases[i]
		pre := cand.rel.Prerelease || catalog.IsPrerelease(cand.version)
		if channel != catalog.ChannelPre && pre {
			continue
		}
		picked = &cand
		break
	}
	if picked == nil {
		return nil, fmt.Errorf("github: no matching release in %s for channel %s", repo, channel)
	}
	assets, err := d.githubAssets(ctx, repo, picked.rel.TagName)
	if err != nil {
		return nil, err
	}
	picked.rel.Assets = assets

	sel := &githubSelection{
		release:     picked.rel,
		version:     picked.version,
		tagTemplate: tagTemplate,
		tagStable:   tagStable,
		warnings:    []string{},
	}
	rawAssets := make([]Asset, 0, len(assets))
	for _, a := range assets {
		sha := ""
		digest := strings.ToLower(a.Digest)
		if strings.HasPrefix(digest, "sha256:") {
			sha = strings.TrimPrefix(digest, "sha256:")
		}
		rawAssets = append(rawAssets, Asset{
			URL:      a.BrowserDownloadURL,
			Filename: a.Name,
			SHA256:   sha,
			Size:     a.Size,
			Format:   formatOf(a.Name),
		})
	}

	usedChecksumFile := false
	missingAny := false
	for _, a := range rawAssets {
		if !validSHA256(a.SHA256) && !isExcludedAsset(strings.ToLower(a.Filename)) {
			missingAny = true
		}
	}
	if missingAny {
		if sums, ok := d.fetchChecksumFile(ctx, assets); ok {
			for i := range rawAssets {
				if validSHA256(rawAssets[i].SHA256) {
					continue
				}
				if sum, ok := sums[rawAssets[i].Filename]; ok {
					rawAssets[i].SHA256 = sum
					usedChecksumFile = true
				}
			}
		}
	}

	picks, warnings, ambiguous := catalogueAssets(rawAssets, commandHint, picked.version, preferences)
	sel.picks = picks
	sel.warnings = append(sel.warnings, warnings...)
	sel.ambiguous = ambiguous
	sel.assets = releaseAssetsFromPicks(picks)
	sel.candidates = assetCandidatesFromPicks(picks)
	sel.draftAssets = draftAssetsFromPicks(picks)

	allHaveSHA := len(sel.assets) > 0
	for _, a := range sel.assets {
		if !validSHA256(a.SHA256) {
			allHaveSHA = false
		}
	}
	if allHaveSHA {
		if usedChecksumFile {
			sel.checksumSource = ChecksumFile
		} else {
			sel.checksumSource = ChecksumGitHubDigest
		}
	} else {
		sel.checksumSource = ChecksumNone
		sel.needsSHA = true
		if len(sel.assets) == 0 {
			sel.warnings = append(sel.warnings, "no platform assets recognized; add assets manually")
		}
		for _, a := range sel.assets {
			if !validSHA256(a.SHA256) {
				sel.warnings = append(sel.warnings, "missing sha256 for "+a.OS+"/"+a.Arch+" ("+a.Filename+")")
			}
		}
	}
	return sel, nil
}

func (d *Discoverer) fetchChecksumFile(ctx context.Context, all []ghAsset) (map[string]string, bool) {
	var checksum *ghAsset
	for i := range all {
		lower := strings.ToLower(all[i].Name)
		if strings.HasSuffix(lower, ".sig") || strings.HasSuffix(lower, ".asc") {
			continue
		}
		if strings.Contains(lower, "checksum") || strings.Contains(lower, "sha256sum") {
			checksum = &all[i]
			break
		}
	}
	if checksum == nil || checksum.BrowserDownloadURL == "" {
		return nil, false
	}
	resp, err := d.fetch.Get(ctx, checksum.BrowserDownloadURL, 512<<10)
	if err != nil || resp.Status != http.StatusOK {
		return nil, false
	}
	sums := parseChecksumFile(resp.Body)
	if len(sums) == 0 {
		return nil, false
	}
	return sums, true
}

func (d *Discoverer) githubDraft(ctx context.Context, rawURL, repo string) (Draft, error) {
	command := repoBase(repo)
	sel, err := d.githubSelect(ctx, repo, command, catalog.ChannelStable, nil)
	if err != nil {
		return Draft{}, err
	}
	draft := baseDraft()
	draft.URL = rawURL
	draft.Driver = "release"
	draft.Source = repo
	draft.LatestVersion = sel.version
	draft.TagTemplate = sel.tagTemplate
	draft.AssetTemplate = firstAssetTemplate(sel.picks, sel.version)
	draft.ChecksumSource = sel.checksumSource
	draft.Command = command
	draft.Warnings = append(draft.Warnings, sel.warnings...)
	draft.AssetAmbiguous = sel.ambiguous
	draft.Assets = sel.draftAssets
	draft.UpstreamTag = sel.release.TagName
	draft.UpstreamURL = sel.release.HTMLURL
	if draft.UpstreamURL == "" {
		draft.UpstreamURL = d.githubBase() + "/" + repo
	}
	if !sel.tagStable {
		draft.Warnings = append(draft.Warnings, "tag template is not stable across recent releases; fill it manually")
	}
	return draft, nil
}
