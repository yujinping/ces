package discover

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/yujinping/ces/ces-server/internal/catalog"
)

type Options struct {
	Timeout          time.Duration
	MaxBytes         int64
	MaxDownloadBytes int64
	GitHubWeb        string
	NPMRegistry      string
	BrewAPI          string
	Fetcher          Fetcher
}

type Discoverer struct {
	opts  Options
	fetch Fetcher
}

func New(opts Options) *Discoverer {
	if opts.Timeout <= 0 {
		opts.Timeout = 10 * time.Second
	}
	if opts.MaxBytes <= 0 {
		opts.MaxBytes = 2 << 20
	}
	if opts.MaxDownloadBytes <= 0 {
		opts.MaxDownloadBytes = 64 << 20
	}
	if opts.GitHubWeb == "" {
		opts.GitHubWeb = "https://github.com"
	}
	if opts.NPMRegistry == "" {
		opts.NPMRegistry = "https://registry.npmjs.org"
	}
	if opts.BrewAPI == "" {
		opts.BrewAPI = "https://formulae.brew.sh/api"
	}
	fetch := opts.Fetcher
	if fetch == nil {
		hf := NewHTTPFetcher()
		hf.Timeout = opts.Timeout
		hf.Proxy = envProxyFunc()
		fetch = hf
	}
	return &Discoverer{opts: opts, fetch: fetch}
}

// Discover parses a URL and returns an editable draft. It never writes to the
// database; the admin must confirm the draft via the tool create endpoint.
func (d *Discoverer) Discover(ctx context.Context, rawURL string) (Draft, error) {
	u, err := parseInputURL(rawURL)
	if err != nil {
		return Draft{}, err
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case host == "api.github.com":
		return Draft{}, fmt.Errorf("%w: api.github.com is not supported; paste a github.com repository or release URL", ErrInvalidURL)
	case host == "github.com" || host == "www.github.com":
		repo, ok := parseGitHubRepo(u)
		if !ok {
			return Draft{}, fmt.Errorf("%w: github url must include owner/repo", ErrInvalidURL)
		}
		return d.githubDraft(ctx, strings.TrimSpace(rawURL), repo)
	case host == "www.npmjs.com" || host == "npmjs.com":
		pkg, ok := parseNPMWebURL(u)
		if !ok {
			return Draft{}, fmt.Errorf("%w: npm url must include a package name", ErrInvalidURL)
		}
		return d.npmDraft(ctx, strings.TrimSpace(rawURL), pkg)
	case host == "registry.npmjs.org":
		pkg, ok := parseNPMRegistryURL(u)
		if !ok {
			return Draft{}, fmt.Errorf("%w: npm registry url must include a package name", ErrInvalidURL)
		}
		return d.npmDraft(ctx, strings.TrimSpace(rawURL), pkg)
	case host == "formulae.brew.sh":
		formula, ok := parseBrewURL(u)
		if !ok {
			return Draft{}, fmt.Errorf("%w: brew url must point at /formula/<name>", ErrInvalidURL)
		}
		return d.brewDraft(ctx, strings.TrimSpace(rawURL), formula)
	default:
		return d.directDraft(ctx, u, strings.TrimSpace(rawURL))
	}
}

// Check re-runs upstream discovery for a saved tool source. It returns the
// newest release matching channel, or ErrNoUpstream for direct URLs.
func (d *Discoverer) Check(ctx context.Context, src catalog.Source, install catalog.InstallDesc, channel string) (*Release, []string, error) {
	switch src.Type {
	case "github_release", "github":
		if src.Repo == "" {
			return nil, nil, fmt.Errorf("%w: missing repo", ErrInvalidURL)
		}
		hint := install.Command
		if hint == "" {
			hint = repoBase(src.Repo)
		}
		sel, err := d.githubSelect(ctx, src.Repo, hint, channel, install.AssetPreferences)
		if err != nil {
			return nil, nil, err
		}
		rel := &Release{
			Version:    sel.version,
			Tag:        sel.release.TagName,
			URL:        sel.release.HTMLURL,
			Assets:     sel.assets,
			Candidates: sel.candidates,
		}
		if sel.needsSHA {
			rel.BlockReason = "missing sha256 for platform assets"
		}
		return rel, sel.warnings, nil
	case "npm":
		if src.Package == "" {
			return nil, nil, fmt.Errorf("%w: missing npm package", ErrInvalidURL)
		}
		doc, err := d.fetchNPM(ctx, src.Package)
		if err != nil {
			return nil, nil, err
		}
		version := doc.DistTags["latest"]
		if channel == catalog.ChannelPre {
			if next := doc.DistTags["next"]; next != "" {
				version = next
			}
		}
		if version == "" {
			return nil, nil, fmt.Errorf("npm: package %s has no latest version", src.Package)
		}
		return &Release{Version: version, URL: src.URL}, nil, nil
	case "brew":
		if src.Formula == "" {
			return nil, nil, fmt.Errorf("%w: missing brew formula", ErrInvalidURL)
		}
		doc, err := d.fetchBrew(ctx, src.Formula)
		if err != nil {
			return nil, nil, err
		}
		version := doc.Versions["stable"]
		if version == "" {
			return nil, nil, fmt.Errorf("brew: formula %s has no stable version", src.Formula)
		}
		return &Release{Version: version, URL: src.URL}, nil, nil
	case "direct":
		return nil, nil, ErrNoUpstream
	default:
		return nil, nil, ErrNoUpstream
	}
}

func parseInputURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("%w: empty url", ErrInvalidURL)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidURL, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("%w: scheme %q", ErrInvalidURL, u.Scheme)
	}
	if u.Hostname() == "" {
		return nil, fmt.Errorf("%w: missing host", ErrInvalidURL)
	}
	return u, nil
}

func pathSegments(p string) []string {
	parts := strings.Split(p, "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func parseGitHubRepo(u *url.URL) (string, bool) {
	segs := pathSegments(u.Path)
	if len(segs) < 2 {
		return "", false
	}
	owner := segs[0]
	name := strings.TrimSuffix(segs[1], ".git")
	if owner == "" || name == "" {
		return "", false
	}
	return owner + "/" + name, true
}

func repoBase(repo string) string {
	parts := strings.Split(repo, "/")
	base := parts[len(parts)-1]
	return strings.ToLower(strings.TrimSuffix(base, ".git"))
}

func parseNPMWebURL(u *url.URL) (string, bool) {
	segs := pathSegments(u.Path)
	if len(segs) < 2 || segs[0] != "package" {
		return "", false
	}
	rest := segs[1:]
	if strings.HasPrefix(rest[0], "@") {
		if len(rest) < 2 {
			return "", false
		}
		return strings.TrimSuffix(rest[0]+"/"+rest[1], "/"), true
	}
	return rest[0], true
}

func parseNPMRegistryURL(u *url.URL) (string, bool) {
	raw := strings.Trim(u.EscapedPath(), "/")
	if raw == "" {
		return "", false
	}
	decoded, err := url.PathUnescape(raw)
	if err != nil {
		return "", false
	}
	return strings.Trim(decoded, "/"), decoded != ""
}

func parseBrewURL(u *url.URL) (string, bool) {
	segs := pathSegments(u.Path)
	for i, seg := range segs {
		if seg == "formula" && i+1 < len(segs) {
			return strings.TrimSuffix(segs[i+1], ".json"), true
		}
	}
	return "", false
}
