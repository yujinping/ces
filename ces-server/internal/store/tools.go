package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/yujinping/ces/ces-server/internal/catalog"
)

type ToolTargets struct {
	Mode       string   `json:"mode"`
	MachineIDs []string `json:"machine_ids"`
	GroupIDs   []string `json:"group_ids"`
}

func (t ToolTargets) Normalize() ToolTargets {
	out := ToolTargets{Mode: t.Mode, MachineIDs: dedupeStrings(t.MachineIDs), GroupIDs: dedupeStrings(t.GroupIDs)}
	if out.Mode == "" {
		out.Mode = "all"
	}
	if out.MachineIDs == nil {
		out.MachineIDs = []string{}
	}
	if out.GroupIDs == nil {
		out.GroupIDs = []string{}
	}
	return out
}

func (t ToolTargets) Validate() error {
	switch t.Mode {
	case "all":
		return nil
	case "machines":
		if len(t.MachineIDs) == 0 {
			return fmt.Errorf("%w: machines target mode requires machine_ids", ErrInvalid)
		}
		return nil
	case "groups":
		if len(t.GroupIDs) == 0 {
			return fmt.Errorf("%w: groups target mode requires group_ids", ErrInvalid)
		}
		return nil
	default:
		return fmt.Errorf("%w: unknown target mode %q", ErrInvalid, t.Mode)
	}
}

func dedupeStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

type AssetInput struct {
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	URL         string `json:"url"`
	Filename    string `json:"filename"`
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
	Format      string `json:"format"`
	Entry       string `json:"entry"`
	NeedsChoice bool   `json:"needs_choice,omitempty"`
}

type ToolVersionInput struct {
	Version     string
	UpstreamTag string
	UpstreamURL string
	Status      string
	BlockReason string
	Assets      []AssetInput
	Candidates  []AssetInput
}

type AssetChoice struct {
	Platform string
	URL      string
}

type CreateToolInput struct {
	Kind       string
	Name       string
	Driver     string
	Source     catalog.Source
	Install    catalog.InstallDesc
	Track      string
	Channel    string
	Enabled    bool
	Targets    ToolTargets
	Version    ToolVersionInput
	SetDesired bool
}

type Tool struct {
	ID                string
	Kind              string
	Name              string
	Driver            string
	Source            catalog.Source
	Install           catalog.InstallDesc
	Track             string
	Channel           string
	Enabled           bool
	TargetMode        string
	TargetMachineIDs  []string
	TargetGroupIDs    []string
	DesiredVersionID  *string
	DesiredVersion    string
	LatestVersion     string
	LatestVersionID   string
	LatestStatus      string
	LatestBlockReason string
	LastCheckedAt     *string
	LastCheckStatus   string
	LastCheckError    string
	CreatedAt         string
	UpdatedAt         string
}

type ToolVersion struct {
	ID           string
	ToolID       string
	Version      string
	UpstreamTag  string
	UpstreamURL  string
	Status       string
	BlockReason  string
	DiscoveredAt string
	CreatedAt    string
	Assets       []Asset
	Candidates   []Asset
}

type Asset struct {
	ID          string
	VersionID   string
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

func encodeAssetCandidates(candidates []AssetInput) (string, error) {
	if candidates == nil {
		candidates = []AssetInput{}
	}
	raw, err := json.Marshal(candidates)
	if err != nil {
		return "", fmt.Errorf("store: encode asset candidates: %w", err)
	}
	return string(raw), nil
}

func decodeAssetCandidates(raw string) ([]Asset, error) {
	if strings.TrimSpace(raw) == "" {
		return []Asset{}, nil
	}
	var inputs []AssetInput
	if err := json.Unmarshal([]byte(raw), &inputs); err != nil {
		return nil, fmt.Errorf("store: decode asset candidates: %w", err)
	}
	out := make([]Asset, 0, len(inputs))
	for _, in := range inputs {
		out = append(out, Asset{
			OS: in.OS, Arch: in.Arch, URL: in.URL, Filename: in.Filename,
			SHA256: in.SHA256, Size: in.Size, Format: in.Format, Entry: in.Entry, NeedsChoice: in.NeedsChoice,
		})
	}
	return out, nil
}

func encodeStoredAssetCandidates(candidates []Asset) (string, error) {
	inputs := make([]AssetInput, 0, len(candidates))
	for _, candidate := range candidates {
		inputs = append(inputs, AssetInput{
			OS: candidate.OS, Arch: candidate.Arch, URL: candidate.URL, Filename: candidate.Filename,
			SHA256: candidate.SHA256, Size: candidate.Size, Format: candidate.Format, Entry: candidate.Entry,
			NeedsChoice: candidate.NeedsChoice,
		})
	}
	return encodeAssetCandidates(inputs)
}

const toolVersionSelectColumns = `id, tool_id, version, upstream_tag, upstream_url, status, block_reason, candidates_json, discovered_at, created_at`

func scanToolVersion(scanner interface{ Scan(...any) error }) (ToolVersion, error) {
	var v ToolVersion
	var candidatesJSON string
	if err := scanner.Scan(&v.ID, &v.ToolID, &v.Version, &v.UpstreamTag, &v.UpstreamURL, &v.Status, &v.BlockReason, &candidatesJSON, &v.DiscoveredAt, &v.CreatedAt); err != nil {
		return ToolVersion{}, err
	}
	candidates, err := decodeAssetCandidates(candidatesJSON)
	if err != nil {
		return ToolVersion{}, err
	}
	v.Candidates = candidates
	return v, nil
}

func (v ToolVersion) CatalogView() catalog.VersionView {
	out := catalog.VersionView{Version: v.Version, Assets: make([]catalog.AssetView, 0, len(v.Assets))}
	for _, a := range v.Assets {
		out.Assets = append(out.Assets, catalog.AssetView{
			OS: a.OS, Arch: a.Arch, URL: a.URL, Filename: a.Filename,
			SHA256: a.SHA256, Size: a.Size, Format: a.Format, Entry: a.Entry,
		})
	}
	return out
}

const toolSelectColumns = `t.id, t.kind, t.name, t.driver, t.source_json, t.install_json, t.track, t.channel,
	t.enabled, t.target_mode, t.desired_version_id, COALESCE(dv.version, ''), t.last_checked_at,
	t.last_check_status, t.last_check_error, t.created_at, t.updated_at`

func scanToolBase(scanner interface{ Scan(...any) error }) (Tool, error) {
	var t Tool
	var sourceJSON, installJSON string
	var enabled int
	var desiredID, lastChecked sql.NullString
	err := scanner.Scan(&t.ID, &t.Kind, &t.Name, &t.Driver, &sourceJSON, &installJSON, &t.Track, &t.Channel,
		&enabled, &t.TargetMode, &desiredID, &t.DesiredVersion, &lastChecked, &t.LastCheckStatus, &t.LastCheckError,
		&t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return Tool{}, err
	}
	t.Enabled = enabled != 0
	t.DesiredVersionID = nullStringPtr(desiredID)
	t.LastCheckedAt = nullStringPtr(lastChecked)
	if err := json.Unmarshal([]byte(sourceJSON), &t.Source); err != nil {
		return Tool{}, fmt.Errorf("store: decode tool source: %w", err)
	}
	if err := json.Unmarshal([]byte(installJSON), &t.Install); err != nil {
		return Tool{}, fmt.Errorf("store: decode tool install: %w", err)
	}
	return t, nil
}

func (s *Store) hydrateTool(ctx context.Context, q queryer, t *Tool) error {
	t.TargetMachineIDs = []string{}
	t.TargetGroupIDs = []string{}
	rows, err := q.QueryContext(ctx,
		`SELECT target_type, target_id FROM tool_targets WHERE tool_id = ? ORDER BY target_type, target_id`, t.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var kind, id string
		if err := rows.Scan(&kind, &id); err != nil {
			rows.Close()
			return err
		}
		if kind == "machine" {
			t.TargetMachineIDs = append(t.TargetMachineIDs, id)
		} else {
			t.TargetGroupIDs = append(t.TargetGroupIDs, id)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	versions, err := s.listVersionMeta(ctx, q, t.ID)
	if err != nil {
		return err
	}
	if len(versions) > 0 {
		names := make([]string, 0, len(versions))
		byName := make(map[string]ToolVersion, len(versions))
		for _, v := range versions {
			names = append(names, v.Version)
			byName[v.Version] = v
		}
		if latest, ok := catalog.LatestVersion(names, t.Channel == catalog.ChannelPre); ok {
			t.LatestVersion = latest
			lv := byName[latest]
			t.LatestVersionID = lv.ID
			t.LatestStatus = lv.Status
			t.LatestBlockReason = lv.BlockReason
		} else {
			t.LatestVersion = versions[0].Version
			t.LatestVersionID = versions[0].ID
			t.LatestStatus = versions[0].Status
			t.LatestBlockReason = versions[0].BlockReason
		}
	}
	return nil
}

func (s *Store) listVersionMeta(ctx context.Context, q queryer, toolID string) ([]ToolVersion, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT `+toolVersionSelectColumns+` FROM tool_versions WHERE tool_id = ?`, toolID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ToolVersion, 0)
	for rows.Next() {
		v, err := scanToolVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return catalog.CompareSemver(out[i].Version, out[j].Version) > 0 })
	return out, nil
}

// ValidToolName reports whether name can be used as a stable tool id.
func ValidToolName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case r == '-' || r == '_' || r == '.':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (s *Store) CreateTool(ctx context.Context, in CreateToolInput, actor string) (Tool, error) {
	in.Name = strings.TrimSpace(in.Name)
	if !ValidToolName(in.Name) {
		return Tool{}, fmt.Errorf("%w: tool name must be lowercase letters, digits, '.', '-', '_'", ErrInvalid)
	}
	in.Targets = in.Targets.Normalize()
	if err := in.Targets.Validate(); err != nil {
		return Tool{}, err
	}
	if in.Kind == "" {
		in.Kind = catalog.KindTool
	}
	if in.Track == "" {
		in.Track = catalog.TrackLatest
	}
	if in.Channel == "" {
		in.Channel = catalog.ChannelStable
	}
	if in.Install.Driver != "" && in.Driver == "" {
		in.Driver = in.Install.Driver
	}
	if in.Install.Driver == "" {
		in.Install.Driver = in.Driver
	}
	var out Tool
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		now := s.timestamp()
		var existing string
		err := tx.QueryRowContext(ctx, `SELECT id FROM tools WHERE name = ?`, in.Name).Scan(&existing)
		if err == nil {
			return fmt.Errorf("%w: tool %q already exists", ErrConflict, in.Name)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		sourceJSON, err := json.Marshal(in.Source)
		if err != nil {
			return err
		}
		installJSON, err := json.Marshal(in.Install)
		if err != nil {
			return err
		}
		id := in.Name
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO tools (id, kind, name, driver, source_json, install_json, track, channel, enabled, target_mode, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, in.Kind, in.Name, in.Driver, string(sourceJSON), string(installJSON), in.Track, in.Channel,
			boolToInt(in.Enabled), in.Targets.Mode, now, now); err != nil {
			return err
		}
		if err := replaceTargetsTx(ctx, tx, id, in.Targets); err != nil {
			return err
		}
		var versionID string
		if strings.TrimSpace(in.Version.Version) != "" {
			versionID, err = insertVersionTx(ctx, tx, now, id, in.Version)
			if err != nil {
				return err
			}
		}
		if in.SetDesired && versionID != "" {
			if _, err := tx.ExecContext(ctx, `UPDATE tools SET desired_version_id = ?, updated_at = ? WHERE id = ?`, versionID, now, id); err != nil {
				return err
			}
		}
		if err := insertAuditTx(ctx, tx, s.now(), actor, "tool.create", "tool", id,
			"created tool "+in.Name, map[string]any{
				"name": in.Name, "driver": in.Driver, "track": in.Track,
				"version": in.Version.Version, "target_mode": in.Targets.Mode,
			}); err != nil {
			return err
		}
		out, err = s.getToolByIDTx(ctx, tx, id)
		return err
	})
	if err != nil {
		return Tool{}, err
	}
	return out, nil
}

func replaceTargetsTx(ctx context.Context, tx *sql.Tx, toolID string, targets ToolTargets) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM tool_targets WHERE tool_id = ?`, toolID); err != nil {
		return err
	}
	if targets.Mode == "machines" {
		for _, id := range targets.MachineIDs {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tool_targets (tool_id, target_type, target_id) VALUES (?, 'machine', ?)`, toolID, id); err != nil {
				return err
			}
		}
	}
	if targets.Mode == "groups" {
		for _, id := range targets.GroupIDs {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO tool_targets (tool_id, target_type, target_id) VALUES (?, 'group', ?)`, toolID, id); err != nil {
				return err
			}
		}
	}
	return nil
}

func insertVersionTx(ctx context.Context, tx *sql.Tx, now, toolID string, in ToolVersionInput) (string, error) {
	versionID := newID("ver")
	status := in.Status
	if status == "" {
		status = "ready"
	}
	candidatesJSON, err := encodeAssetCandidates(in.Candidates)
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO tool_versions (id, tool_id, version, upstream_tag, upstream_url, status, block_reason, candidates_json, discovered_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		versionID, toolID, in.Version, in.UpstreamTag, in.UpstreamURL, status, in.BlockReason, candidatesJSON, now, now); err != nil {
		return "", err
	}
	if err := replaceAssetsTx(ctx, tx, versionID, in.Assets); err != nil {
		return "", err
	}
	return versionID, nil
}

func replaceAssetsTx(ctx context.Context, tx *sql.Tx, versionID string, assets []AssetInput) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM tool_assets WHERE version_id = ?`, versionID); err != nil {
		return err
	}
	for _, a := range assets {
		if strings.TrimSpace(a.OS) == "" || strings.TrimSpace(a.Arch) == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO tool_assets (id, version_id, os, arch, url, filename, sha256, size, format, entry)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT(version_id, os, arch) DO UPDATE SET
			   url = excluded.url, filename = excluded.filename, sha256 = excluded.sha256,
			   size = excluded.size, format = excluded.format, entry = excluded.entry`,
			newID("ast"), versionID, a.OS, a.Arch, a.URL, a.Filename, a.SHA256, a.Size, a.Format, a.Entry); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) getToolByIDTx(ctx context.Context, tx *sql.Tx, id string) (Tool, error) {
	row := tx.QueryRowContext(ctx,
		`SELECT `+toolSelectColumns+` FROM tools t LEFT JOIN tool_versions dv ON dv.id = t.desired_version_id WHERE t.id = ?`, id)
	t, err := scanToolBase(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Tool{}, ErrNotFound
	}
	if err != nil {
		return Tool{}, err
	}
	if err := s.hydrateTool(ctx, tx, &t); err != nil {
		return Tool{}, err
	}
	return t, nil
}

func (s *Store) GetTool(ctx context.Context, id string) (Tool, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+toolSelectColumns+` FROM tools t LEFT JOIN tool_versions dv ON dv.id = t.desired_version_id WHERE t.id = ?`, id)
	t, err := scanToolBase(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Tool{}, ErrNotFound
	}
	if err != nil {
		return Tool{}, err
	}
	if err := s.hydrateTool(ctx, s.db, &t); err != nil {
		return Tool{}, err
	}
	return t, nil
}

func (s *Store) GetToolByName(ctx context.Context, name string) (Tool, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+toolSelectColumns+` FROM tools t LEFT JOIN tool_versions dv ON dv.id = t.desired_version_id WHERE t.name = ?`, name)
	t, err := scanToolBase(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Tool{}, ErrNotFound
	}
	if err != nil {
		return Tool{}, err
	}
	if err := s.hydrateTool(ctx, s.db, &t); err != nil {
		return Tool{}, err
	}
	return t, nil
}

func (s *Store) ListTools(ctx context.Context, kind string) ([]Tool, error) {
	query := `SELECT ` + toolSelectColumns + ` FROM tools t LEFT JOIN tool_versions dv ON dv.id = t.desired_version_id`
	var args []any
	if kind != "" {
		query += ` WHERE t.kind = ?`
		args = append(args, kind)
	}
	query += ` ORDER BY t.name`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	out := make([]Tool, 0)
	for rows.Next() {
		t, err := scanToolBase(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for i := range out {
		if err := s.hydrateTool(ctx, s.db, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

type ToolFieldsPatch struct {
	Name          *string
	Enabled       *bool
	Channel       *string
	Command       *string
	Dir           *string
	TagTemplate   *string
	AssetTemplate *string
	Targets       *ToolTargets
}

func (s *Store) UpdateToolFields(ctx context.Context, id string, patch ToolFieldsPatch, actor string) (Tool, error) {
	var out Tool
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		tool, err := s.getToolByIDTx(ctx, tx, id)
		if err != nil {
			return err
		}
		changes := map[string]any{}
		if patch.Name != nil && strings.TrimSpace(*patch.Name) != "" && *patch.Name != tool.Name {
			var existing string
			err := tx.QueryRowContext(ctx, `SELECT id FROM tools WHERE name = ? AND id <> ?`, *patch.Name, id).Scan(&existing)
			if err == nil {
				return fmt.Errorf("%w: tool %q already exists", ErrConflict, *patch.Name)
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			changes["name"] = map[string]string{"from": tool.Name, "to": *patch.Name}
			tool.Name = *patch.Name
		}
		if patch.Enabled != nil && *patch.Enabled != tool.Enabled {
			changes["enabled"] = *patch.Enabled
			tool.Enabled = *patch.Enabled
		}
		if patch.Channel != nil && *patch.Channel != tool.Channel {
			if *patch.Channel != catalog.ChannelStable && *patch.Channel != catalog.ChannelPre {
				return fmt.Errorf("%w: invalid channel %q", ErrInvalid, *patch.Channel)
			}
			changes["channel"] = map[string]string{"from": tool.Channel, "to": *patch.Channel}
			tool.Channel = *patch.Channel
		}
		if patch.Command != nil {
			changes["command"] = *patch.Command
			tool.Install.Command = *patch.Command
		}
		if patch.Dir != nil {
			changes["dir"] = *patch.Dir
			tool.Install.Dir = *patch.Dir
		}
		if patch.TagTemplate != nil {
			changes["tag_template"] = *patch.TagTemplate
			tool.Install.TagTemplate = *patch.TagTemplate
		}
		if patch.AssetTemplate != nil {
			changes["asset_template"] = *patch.AssetTemplate
			tool.Install.AssetTemplate = *patch.AssetTemplate
		}
		if patch.Targets != nil {
			normalized := patch.Targets.Normalize()
			if err := normalized.Validate(); err != nil {
				return err
			}
			changes["targets"] = normalized
			tool.TargetMode = normalized.Mode
			if err := replaceTargetsTx(ctx, tx, id, normalized); err != nil {
				return err
			}
		}
		installJSON, err := json.Marshal(tool.Install)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE tools SET name = ?, driver = ?, install_json = ?, channel = ?, enabled = ?, target_mode = ?, updated_at = ? WHERE id = ?`,
			tool.Name, tool.Install.Driver, string(installJSON), tool.Channel, boolToInt(tool.Enabled), tool.TargetMode, s.timestamp(), id); err != nil {
			return err
		}
		if err := insertAuditTx(ctx, tx, s.now(), actor, "tool.update", "tool", id, "updated tool "+tool.Name, changes); err != nil {
			return err
		}
		out, err = s.getToolByIDTx(ctx, tx, id)
		return err
	})
	if err != nil {
		return Tool{}, err
	}
	return out, nil
}

func (s *Store) DeleteTool(ctx context.Context, id, actor string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		var name string
		err := tx.QueryRowContext(ctx, `SELECT name FROM tools WHERE id = ?`, id).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tools WHERE id = ?`, id); err != nil {
			return err
		}
		return insertAuditTx(ctx, tx, s.now(), actor, "tool.delete", "tool", id, "deleted tool "+name, map[string]any{"name": name})
	})
}

func (s *Store) SetToolTrack(ctx context.Context, id, track, actor string) (Tool, error) {
	if track != catalog.TrackLatest && track != catalog.TrackPinned {
		return Tool{}, fmt.Errorf("%w: invalid track %q", ErrInvalid, track)
	}
	var out Tool
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		tool, err := s.getToolByIDTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if tool.Track != track {
			if _, err := tx.ExecContext(ctx, `UPDATE tools SET track = ?, updated_at = ? WHERE id = ?`, track, s.timestamp(), id); err != nil {
				return err
			}
			if err := insertAuditTx(ctx, tx, s.now(), actor, "tool.track", "tool", id,
				"set track to "+track, map[string]string{"from": tool.Track, "to": track}); err != nil {
				return err
			}
		}
		out, err = s.getToolByIDTx(ctx, tx, id)
		return err
	})
	if err != nil {
		return Tool{}, err
	}
	return out, nil
}

// SetDesiredVersionPinned manually sets the desired version and forces the tool
// to pinned so the next scheduler pass cannot immediately override the change.
func (s *Store) SetDesiredVersionPinned(ctx context.Context, id, versionID, actor, reason string, rollback bool) (Tool, error) {
	var out Tool
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		tool, err := s.getToolByIDTx(ctx, tx, id)
		if err != nil {
			return err
		}
		var targetVersion string
		err = tx.QueryRowContext(ctx, `SELECT version FROM tool_versions WHERE id = ? AND tool_id = ?`, versionID, id).Scan(&targetVersion)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: version does not belong to tool", ErrInvalid)
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE tools SET desired_version_id = ?, track = 'pinned', updated_at = ? WHERE id = ?`,
			versionID, s.timestamp(), id); err != nil {
			return err
		}
		action := "version.manual_set"
		if rollback {
			action = "version.rollback"
		}
		if err := insertAuditTx(ctx, tx, s.now(), actor, action, "tool", id,
			"set desired version to "+targetVersion, map[string]any{
				"from": tool.DesiredVersion, "to": targetVersion, "reason": reason, "track": catalog.TrackPinned,
			}); err != nil {
			return err
		}
		out, err = s.getToolByIDTx(ctx, tx, id)
		return err
	})
	if err != nil {
		return Tool{}, err
	}
	return out, nil
}

// ApplyAutoPromotion updates the desired version of a latest-track tool. It
// re-checks the track inside the transaction so a concurrent manual pin wins.
func (s *Store) ApplyAutoPromotion(ctx context.Context, id, versionID, actor string) (bool, error) {
	changed := false
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		tool, err := s.getToolByIDTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if tool.Track != catalog.TrackLatest || !tool.Enabled {
			return nil
		}
		if tool.DesiredVersionID != nil && *tool.DesiredVersionID == versionID {
			return nil
		}
		var targetVersion string
		err = tx.QueryRowContext(ctx, `SELECT version FROM tool_versions WHERE id = ? AND tool_id = ?`, versionID, id).Scan(&targetVersion)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: version does not belong to tool", ErrInvalid)
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tools SET desired_version_id = ?, updated_at = ? WHERE id = ?`, versionID, s.timestamp(), id); err != nil {
			return err
		}
		if err := insertAuditTx(ctx, tx, s.now(), actor, "version.auto_promote", "tool", id,
			"auto promoted desired version to "+targetVersion, map[string]any{
				"from": tool.DesiredVersion, "to": targetVersion,
			}); err != nil {
			return err
		}
		changed = true
		return nil
	})
	return changed, err
}

// UpdateToolCheck records the outcome of an upstream check.
func (s *Store) UpdateToolCheck(ctx context.Context, id, status, errMsg string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE tools SET last_checked_at = ?, last_check_status = ?, last_check_error = ?, updated_at = ? WHERE id = ?`,
		s.timestamp(), status, errMsg, s.timestamp(), id)
	return err
}

func (s *Store) ListToolVersions(ctx context.Context, toolID string) ([]ToolVersion, error) {
	versions, err := s.listVersionMeta(ctx, s.db, toolID)
	if err != nil {
		return nil, err
	}
	for i := range versions {
		assets, err := s.listAssetsFor(ctx, s.db, versions[i].ID)
		if err != nil {
			return nil, err
		}
		versions[i].Assets = assets
	}
	return versions, nil
}

func (s *Store) listAssetsFor(ctx context.Context, q queryer, versionID string) ([]Asset, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT id, version_id, os, arch, url, filename, sha256, size, format, entry
		 FROM tool_assets WHERE version_id = ? ORDER BY os, arch`, versionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Asset, 0)
	for rows.Next() {
		var a Asset
		if err := rows.Scan(&a.ID, &a.VersionID, &a.OS, &a.Arch, &a.URL, &a.Filename, &a.SHA256, &a.Size, &a.Format, &a.Entry); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) GetToolVersion(ctx context.Context, id string) (ToolVersion, error) {
	v, err := scanToolVersion(s.db.QueryRowContext(ctx,
		`SELECT `+toolVersionSelectColumns+` FROM tool_versions WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return ToolVersion{}, ErrNotFound
	}
	if err != nil {
		return ToolVersion{}, err
	}
	v.Assets, err = s.listAssetsFor(ctx, s.db, v.ID)
	return v, err
}

func (s *Store) GetToolVersionByNumber(ctx context.Context, toolID, version string) (ToolVersion, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM tool_versions WHERE tool_id = ? AND version = ?`, toolID, version).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ToolVersion{}, ErrNotFound
	}
	if err != nil {
		return ToolVersion{}, err
	}
	return s.GetToolVersion(ctx, id)
}

func (s *Store) getToolVersionByNumberTx(ctx context.Context, tx *sql.Tx, toolID, version string) (ToolVersion, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT id FROM tool_versions WHERE tool_id = ? AND version = ?`, toolID, version).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ToolVersion{}, ErrNotFound
	}
	if err != nil {
		return ToolVersion{}, err
	}
	return s.getToolVersionTx(ctx, tx, id)
}

func (s *Store) getToolVersionTx(ctx context.Context, tx *sql.Tx, id string) (ToolVersion, error) {
	v, err := scanToolVersion(tx.QueryRowContext(ctx,
		`SELECT `+toolVersionSelectColumns+` FROM tool_versions WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return ToolVersion{}, ErrNotFound
	}
	if err != nil {
		return ToolVersion{}, err
	}
	v.Assets, err = s.listAssetsFor(ctx, tx, v.ID)
	return v, err
}

// UpsertToolVersion inserts a newly discovered version or refreshes an existing
// one's metadata and assets. created reports whether a new row was added.
func (s *Store) UpsertToolVersion(ctx context.Context, toolID string, in ToolVersionInput, actor string) (ToolVersion, bool, error) {
	var out ToolVersion
	created := false
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		now := s.timestamp()
		status := in.Status
		if status == "" {
			status = "ready"
		}
		var existingID string
		err := tx.QueryRowContext(ctx, `SELECT id FROM tool_versions WHERE tool_id = ? AND version = ?`, toolID, in.Version).Scan(&existingID)
		switch {
		case err == nil:
			if in.Candidates != nil {
				candidatesJSON, err := encodeAssetCandidates(in.Candidates)
				if err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx,
					`UPDATE tool_versions SET upstream_tag = ?, upstream_url = ?, status = ?, block_reason = ?, candidates_json = ?, discovered_at = ? WHERE id = ?`,
					in.UpstreamTag, in.UpstreamURL, status, in.BlockReason, candidatesJSON, now, existingID); err != nil {
					return err
				}
			} else if _, err := tx.ExecContext(ctx,
				`UPDATE tool_versions SET upstream_tag = ?, upstream_url = ?, status = ?, block_reason = ?, discovered_at = ? WHERE id = ?`,
				in.UpstreamTag, in.UpstreamURL, status, in.BlockReason, now, existingID); err != nil {
				return err
			}
			if err := replaceAssetsTx(ctx, tx, existingID, in.Assets); err != nil {
				return err
			}
			out, err = s.getToolVersionTx(ctx, tx, existingID)
			return err
		case errors.Is(err, sql.ErrNoRows):
			id, err := insertVersionTx(ctx, tx, now, toolID, in)
			if err != nil {
				return err
			}
			created = true
			if err := insertAuditTx(ctx, tx, s.now(), actor, "version.discovered", "tool", toolID,
				"discovered version "+in.Version, map[string]any{"version": in.Version, "status": status, "block_reason": in.BlockReason}); err != nil {
				return err
			}
			out, err = s.getToolVersionTx(ctx, tx, id)
			return err
		default:
			return err
		}
	})
	if err != nil {
		return ToolVersion{}, false, err
	}
	return out, created, nil
}

// ChoosePlatformAsset switches the selected asset for one platform on the
// current desired version and remembers its filename template for later checks.
func (s *Store) ChoosePlatformAsset(ctx context.Context, toolID string, choice AssetChoice, actor string) (Tool, error) {
	platform := strings.ToLower(strings.TrimSpace(choice.Platform))
	choiceURL := strings.TrimSpace(choice.URL)
	parts := strings.SplitN(platform, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || choiceURL == "" {
		return Tool{}, fmt.Errorf("%w: platform (os/arch) and asset URL are required", ErrInvalid)
	}
	osName, arch := parts[0], parts[1]

	var out Tool
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		tool, err := s.getToolByIDTx(ctx, tx, toolID)
		if err != nil {
			return err
		}
		if tool.DesiredVersionID == nil || *tool.DesiredVersionID == "" {
			return fmt.Errorf("%w: tool has no desired version", ErrInvalid)
		}
		version, err := s.getToolVersionTx(ctx, tx, *tool.DesiredVersionID)
		if err != nil {
			return err
		}
		var chosen *Asset
		for i := range version.Candidates {
			candidate := &version.Candidates[i]
			if candidate.OS == osName && candidate.Arch == arch && candidate.URL == choiceURL {
				chosen = candidate
				break
			}
		}
		if chosen == nil {
			return fmt.Errorf("%w: asset is not a candidate for %s", ErrInvalid, platform)
		}
		if !catalog.ValidSHA256(chosen.SHA256) {
			return fmt.Errorf("%w: candidate asset is missing valid sha256", ErrInvalid)
		}
		if strings.TrimSpace(chosen.Filename) == "" {
			return fmt.Errorf("%w: candidate asset is missing filename", ErrInvalid)
		}
		template := catalog.AssetTemplate(chosen.Filename, version.Version)
		for i := range version.Candidates {
			if version.Candidates[i].OS == osName && version.Candidates[i].Arch == arch {
				version.Candidates[i].NeedsChoice = false
			}
		}
		candidatesJSON, err := encodeStoredAssetCandidates(version.Candidates)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tool_versions SET candidates_json = ? WHERE id = ?`, candidatesJSON, version.ID); err != nil {
			return err
		}
		previousFilename := ""
		for _, asset := range version.Assets {
			if asset.OS == osName && asset.Arch == arch {
				previousFilename = asset.Filename
				break
			}
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO tool_assets (id, version_id, os, arch, url, filename, sha256, size, format, entry)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT(version_id, os, arch) DO UPDATE SET
			   url = excluded.url, filename = excluded.filename, sha256 = excluded.sha256,
			   size = excluded.size, format = excluded.format, entry = excluded.entry`,
			newID("ast"), version.ID, osName, arch, chosen.URL, chosen.Filename, chosen.SHA256, chosen.Size, chosen.Format, chosen.Entry); err != nil {
			return err
		}
		if tool.Install.AssetPreferences == nil {
			tool.Install.AssetPreferences = map[string]string{}
		}
		tool.Install.AssetPreferences[platform] = template
		installJSON, err := json.Marshal(tool.Install)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tools SET install_json = ?, updated_at = ? WHERE id = ?`, string(installJSON), s.timestamp(), toolID); err != nil {
			return err
		}
		if err := insertAuditTx(ctx, tx, s.now(), actor, "tool.asset_choice", "tool", toolID,
			"selected "+chosen.Filename+" for "+platform, map[string]any{
				"version": version.Version, "platform": platform, "from": previousFilename,
				"to": chosen.Filename, "template": template,
			}); err != nil {
			return err
		}
		out, err = s.getToolByIDTx(ctx, tx, toolID)
		return err
	})
	if err != nil {
		return Tool{}, err
	}
	return out, nil
}

// ToolsTargetingMachine returns enabled tools of the given kind that apply to a
// machine through all/machine/group targets.
func (s *Store) ToolsTargetingMachine(ctx context.Context, machine Machine, kind string) ([]Tool, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+toolSelectColumns+` FROM tools t LEFT JOIN tool_versions dv ON dv.id = t.desired_version_id
		 WHERE t.kind = ? AND t.enabled = 1 AND (
		   t.target_mode = 'all'
		   OR (t.target_mode = 'machines' AND EXISTS (
		      SELECT 1 FROM tool_targets tt WHERE tt.tool_id = t.id AND tt.target_type = 'machine'
		        AND tt.target_id IN (?, ?)))
		   OR (t.target_mode = 'groups' AND EXISTS (
		      SELECT 1 FROM tool_targets tt WHERE tt.tool_id = t.id AND tt.target_type = 'group'
		        AND tt.target_id = ?))
		 )
		 ORDER BY t.name`, kind, machine.ID, machine.Name, machine.Group)
	if err != nil {
		return nil, err
	}
	out := make([]Tool, 0)
	for rows.Next() {
		t, err := scanToolBase(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for i := range out {
		if err := s.hydrateTool(ctx, s.db, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ToolTargetPlatforms returns the platforms of the machines a tool targets.
// An empty result means no machines are in scope yet.
func (s *Store) ToolTargetPlatforms(ctx context.Context, tool Tool) ([]catalog.Platform, error) {
	var rows *sql.Rows
	var err error
	switch tool.TargetMode {
	case "machines":
		if len(tool.TargetMachineIDs) == 0 {
			return nil, nil
		}
		rows, err = s.db.QueryContext(ctx,
			`SELECT DISTINCT os, arch FROM machines WHERE name IN (`+placeholders(len(tool.TargetMachineIDs))+`)`, toAny(tool.TargetMachineIDs)...)
	case "groups":
		if len(tool.TargetGroupIDs) == 0 {
			return nil, nil
		}
		rows, err = s.db.QueryContext(ctx,
			`SELECT DISTINCT os, arch FROM machines WHERE group_name IN (`+placeholders(len(tool.TargetGroupIDs))+`)`, toAny(tool.TargetGroupIDs)...)
	default:
		rows, err = s.db.QueryContext(ctx, `SELECT DISTINCT os, arch FROM machines`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	platforms := make([]catalog.Platform, 0)
	for rows.Next() {
		var p catalog.Platform
		if err := rows.Scan(&p.OS, &p.Arch); err != nil {
			return nil, err
		}
		platforms = append(platforms, p)
	}
	return catalog.PlatformSet(platforms), rows.Err()
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func toAny(in []string) []any {
	out := make([]any, len(in))
	for i := range in {
		out[i] = in[i]
	}
	return out
}
