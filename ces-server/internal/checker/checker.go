package checker

import (
	"context"
	"errors"

	"github.com/yujinping/ces/ces-server/internal/catalog"
	"github.com/yujinping/ces/ces-server/internal/discover"
	"github.com/yujinping/ces/ces-server/internal/store"
)

// Upstream discovers the newest release for a tool source. *discover.Discoverer
// implements it; tests inject a fake.
type Upstream interface {
	Check(ctx context.Context, src catalog.Source, install catalog.InstallDesc, channel string) (*discover.Release, []string, error)
}

type Checker struct {
	Store    *store.Store
	Upstream Upstream
	Actor    string
}

type Result struct {
	ToolID   string
	Version  string
	Promoted bool
	Blocked  string
}

func (c *Checker) actor() string {
	if c.Actor != "" {
		return c.Actor
	}
	return "scheduler"
}

func toStoreAssets(assets []discover.Asset) []store.AssetInput {
	out := make([]store.AssetInput, 0, len(assets))
	for _, a := range assets {
		out = append(out, store.AssetInput{
			OS: a.OS, Arch: a.Arch, URL: a.URL, Filename: a.Filename,
			SHA256: a.SHA256, Size: a.Size, Format: a.Format, Entry: a.Entry, NeedsChoice: a.NeedsChoice,
		})
	}
	return out
}

func toStoreCandidates(candidates, selected []discover.Asset) []store.AssetInput {
	if len(candidates) == 0 {
		return toStoreAssets(selected)
	}
	return toStoreAssets(candidates)
}

func toCatalogVersion(v store.ToolVersion) catalog.VersionView {
	return v.CatalogView()
}

// CheckTool queries upstream for a tool, records the newest version and
// promotes the desired version when the latest-track rules allow it. Any
// failure keeps the previous desired version intact.
func (c *Checker) CheckTool(ctx context.Context, toolID string) error {
	tool, err := c.Store.GetTool(ctx, toolID)
	if err != nil {
		return err
	}
	release, _, err := c.Upstream.Check(ctx, tool.Source, tool.Install, tool.Channel)
	if errors.Is(err, discover.ErrNoUpstream) {
		return c.Store.UpdateToolCheck(ctx, toolID, "unsupported", "")
	}
	if err != nil {
		_ = c.Store.UpdateToolCheck(ctx, toolID, "error", err.Error())
		return err
	}

	platforms, err := c.Store.ToolTargetPlatforms(ctx, tool)
	if err != nil {
		return err
	}
	status := "ready"
	blockReason := release.BlockReason
	if blockReason == "" {
		ready, reason := catalog.VersionReady(tool.Install, catalog.VersionView{
			Version: release.Version,
			Assets:  toCatalogAssets(release.Assets),
		}, platforms)
		if !ready {
			status = "blocked"
			blockReason = reason
		}
	} else {
		status = "blocked"
	}

	if _, _, err := c.Store.UpsertToolVersion(ctx, toolID, store.ToolVersionInput{
		Version:     release.Version,
		UpstreamTag: release.Tag,
		UpstreamURL: release.URL,
		Status:      status,
		BlockReason: blockReason,
		Assets:      toStoreAssets(release.Assets),
		Candidates:  toStoreCandidates(release.Candidates, release.Assets),
	}, c.actor()); err != nil {
		return err
	}
	if err := c.Store.UpdateToolCheck(ctx, toolID, "ok", ""); err != nil {
		return err
	}
	if tool.Track == catalog.TrackLatest && tool.Enabled {
		if _, err := c.PromoteLatest(ctx, toolID, c.actor()); err != nil {
			return err
		}
	}
	return nil
}

func toCatalogAssets(assets []discover.Asset) []catalog.AssetView {
	out := make([]catalog.AssetView, 0, len(assets))
	for _, a := range assets {
		out = append(out, catalog.AssetView{
			OS: a.OS, Arch: a.Arch, URL: a.URL, Filename: a.Filename,
			SHA256: a.SHA256, Size: a.Size, Format: a.Format, Entry: a.Entry,
		})
	}
	return out
}

// PromoteLatest re-evaluates the latest/pinned policy and applies a promotion
// when the stored versions satisfy all readiness rules.
func (c *Checker) PromoteLatest(ctx context.Context, toolID, actor string) (bool, error) {
	if actor == "" {
		actor = c.actor()
	}
	tool, err := c.Store.GetTool(ctx, toolID)
	if err != nil {
		return false, err
	}
	if tool.Track != catalog.TrackLatest || !tool.Enabled {
		return false, nil
	}
	versions, err := c.Store.ListToolVersions(ctx, toolID)
	if err != nil {
		return false, err
	}
	views := make([]catalog.VersionView, 0, len(versions))
	byVersion := make(map[string]string, len(versions))
	for _, v := range versions {
		views = append(views, toCatalogVersion(v))
		byVersion[v.Version] = v.ID
	}
	platforms, err := c.Store.ToolTargetPlatforms(ctx, tool)
	if err != nil {
		return false, err
	}
	decision := catalog.DecidePromotion(tool.Track, tool.Channel, tool.DesiredVersion, views, tool.Install, platforms)
	if !decision.Promote {
		return false, nil
	}
	versionID, ok := byVersion[decision.Candidate]
	if !ok {
		return false, nil
	}
	return c.Store.ApplyAutoPromotion(ctx, toolID, versionID, actor)
}
