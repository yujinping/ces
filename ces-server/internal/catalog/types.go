package catalog

// Source describes where an upstream version comes from. It is persisted as
// JSON on the tool row and is intentionally provider agnostic.
type Source struct {
	Type    string `json:"type"`
	URL     string `json:"url,omitempty"`
	Repo    string `json:"repo,omitempty"`
	Package string `json:"package,omitempty"`
	Formula string `json:"formula,omitempty"`
}

// InstallDesc is the structured install description persisted for a tool.
// It never contains shell strings; drivers only accept these fixed fields.
type InstallDesc struct {
	Driver           string            `json:"driver"`
	Command          string            `json:"command,omitempty"`
	Dir              string            `json:"dir,omitempty"`
	Package          string            `json:"package,omitempty"`
	Formula          string            `json:"formula,omitempty"`
	TagTemplate      string            `json:"tag_template,omitempty"`
	AssetTemplate    string            `json:"asset_template,omitempty"`
	AssetPreferences map[string]string `json:"asset_preferences,omitempty"`
	Checksum         string            `json:"checksum,omitempty"`
	Entry            string            `json:"entry,omitempty"`
	Format           string            `json:"format,omitempty"`
	Update           []string          `json:"update,omitempty"`
}

type Platform struct {
	OS   string
	Arch string
}

type AssetView struct {
	OS       string
	Arch     string
	URL      string
	Filename string
	SHA256   string
	Size     int64
	Format   string
	Entry    string
}

type VersionView struct {
	Version string
	Assets  []AssetView
}

const (
	TrackLatest   = "latest"
	TrackPinned   = "pinned"
	ChannelStable = "stable"
	ChannelPre    = "prerelease"

	KindTool   = "tool"
	KindClient = "client"
)
