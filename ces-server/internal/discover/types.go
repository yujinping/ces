package discover

import (
	"errors"

	"github.com/yujinping/ces/ces-server/internal/catalog"
)

// ErrNoUpstream is returned when a source type has no automatic upstream check
// (for example a direct artifact URL).
var ErrNoUpstream = errors.New("source has no upstream discovery")

const (
	ChecksumGitHubDigest = "GitHub release page sha256 digest"
	ChecksumFile         = "checksum file"
	ChecksumComputed     = "computed sha256"
	ChecksumNPM          = "npm registry integrity"
	ChecksumBrew         = "Homebrew formula"
	ChecksumNone         = "none"
)

// DraftAsset is the platform asset shape shown and edited in the admin draft.
type DraftAsset struct {
	ID          string `json:"id"`
	Platform    string `json:"platform"`
	Filename    string `json:"filename"`
	URL         string `json:"url"`
	SHA256      string `json:"sha256,omitempty"`
	Kind        string `json:"kind,omitempty"`
	Selected    bool   `json:"selected"`
	NeedsChoice bool   `json:"needs_choice,omitempty"`
}

// Draft is the editable tool description returned by Discover and POSTed back
// by the admin to create a tool. It is never persisted directly.
type Draft struct {
	URL            string       `json:"url"`
	Driver         string       `json:"driver"`
	Source         string       `json:"source"`
	LatestVersion  string       `json:"latest_version"`
	TagTemplate    string       `json:"tag_template"`
	AssetTemplate  string       `json:"asset_template"`
	ChecksumSource string       `json:"checksum_source"`
	Command        string       `json:"command"`
	Track          string       `json:"track"`
	PinnedVersion  string       `json:"pinned_version"`
	AllMachines    bool         `json:"all_machines"`
	Targets        []string     `json:"targets"`
	Warnings       []string     `json:"warnings"`
	AssetAmbiguous bool         `json:"asset_ambiguous"`
	Assets         []DraftAsset `json:"assets"`

	// Upstream metadata carried in memory for the tool version row; not part of
	// the wire draft.
	UpstreamTag string `json:"-"`
	UpstreamURL string `json:"-"`
}

// Asset is the internal normalized asset representation used for persistence
// and target building.
type Asset struct {
	OS          string
	Arch        string
	URL         string
	Filename    string
	SHA256      string
	Size        int64
	Format      string
	Entry       string
	NeedsChoice bool `json:"needs_choice,omitempty"`
}

// Release is the newest upstream version discovered for a tool source.
type Release struct {
	Version     string
	Tag         string
	URL         string
	Assets      []Asset
	Candidates  []Asset
	BlockReason string
}

type assetPick struct {
	OS         string
	Arch       string
	Best       Asset
	Candidates []Asset
	Ambiguous  bool
}

func baseDraft() Draft {
	return Draft{
		Driver:         "release",
		Track:          catalog.TrackLatest,
		AllMachines:    true,
		Targets:        []string{},
		Warnings:       []string{},
		Assets:         []DraftAsset{},
		ChecksumSource: ChecksumNone,
	}
}
