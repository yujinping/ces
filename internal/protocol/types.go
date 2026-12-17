package protocol

const APIVersion = 1

const (
	DriverRelease = "release"
	DriverNPM     = "npm"
	DriverBrew    = "brew"
	DriverSelf    = "self"
)

type SyncRequest struct {
	APIVersion int             `json:"api_version"`
	DryRun     bool            `json:"dry_run,omitempty"`
	Machine    MachineInfo     `json:"machine"`
	Inventory  []InventoryItem `json:"inventory"`
}

type MachineInfo struct {
	InstallID     string `json:"install_id"`
	Name          string `json:"name,omitempty"`
	Hostname      string `json:"hostname"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	ClientVersion string `json:"client_version"`
}

type InventoryItem struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Version string `json:"version,omitempty"`
	Path    string `json:"path,omitempty"`
	Managed bool   `json:"managed"`
}

type SyncResponse struct {
	APIVersion   int           `json:"api_version"`
	StateID      string        `json:"state_id,omitempty"`
	Tools        []ToolTarget  `json:"tools"`
	ClientUpdate *ClientUpdate `json:"client_update,omitempty"`
}

type ToolTarget struct {
	Kind    string      `json:"kind"`
	ID      string      `json:"id"`
	Version string      `json:"version"`
	Install InstallSpec `json:"install"`
	Verify  []string    `json:"verify,omitempty"`
	Blocked string      `json:"blocked,omitempty"`
}

type InstallSpec struct {
	Driver  string       `json:"driver"`
	Release *ReleaseSpec `json:"release,omitempty"`
	NPM     *NPMSpec     `json:"npm,omitempty"`
	Brew    *BrewSpec    `json:"brew,omitempty"`
	Self    *SelfSpec    `json:"self,omitempty"`
}

type Artifact struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Format string `json:"format"`
	Entry  string `json:"entry,omitempty"`
}

type ReleaseSpec struct {
	Artifact Artifact `json:"artifact"`
	Command  string   `json:"command"`
	Dir      string   `json:"dir"`
}

type NPMSpec struct {
	Package string `json:"package"`
	Command string `json:"command"`
}

type BrewSpec struct {
	Formula string `json:"formula"`
	Version string `json:"version"`
	Command string `json:"command"`
}

type SelfSpec struct {
	Command string   `json:"command"`
	Update  []string `json:"update"`
}

type ClientUpdate struct {
	Version  string   `json:"version"`
	Artifact Artifact `json:"artifact"`
	Command  string   `json:"command"`
}

type SyncReportRequest struct {
	APIVersion int          `json:"api_version"`
	StateID    string       `json:"state_id"`
	Results    []SyncResult `json:"results"`
}

type SyncResult struct {
	Surface string `json:"surface"`
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Action  string `json:"action"`
	Status  string `json:"status"`
	From    string `json:"from,omitempty"`
	To      string `json:"to,omitempty"`
	Reason  string `json:"reason,omitempty"`
}
