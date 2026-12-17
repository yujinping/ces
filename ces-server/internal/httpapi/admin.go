package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yujinping/ces/ces-server/internal/auth"
	"github.com/yujinping/ces/ces-server/internal/catalog"
	"github.com/yujinping/ces/ces-server/internal/discover"
	"github.com/yujinping/ces/ces-server/internal/scheduler"
	"github.com/yujinping/ces/ces-server/internal/store"
	"github.com/yujinping/ces/internal/protocol"
)

const (
	adminActor   = "admin"
	onlineWindow = 24 * time.Hour
)

var errInvalidDraft = errors.New("invalid draft")

type toolSummaryResponse struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Driver         string   `json:"driver"`
	DesiredVersion string   `json:"desired_version"`
	LatestVersion  string   `json:"latest_version,omitempty"`
	Track          string   `json:"track"`
	Targets        []string `json:"targets"`
	AllMachines    bool     `json:"all_machines"`
	LastCheckedAt  *string  `json:"last_checked_at,omitempty"`
	Status         string   `json:"status"`
	StatusReason   string   `json:"status_reason,omitempty"`
	Enabled        bool     `json:"enabled"`
}

type toolSourceResponse struct {
	Kind    string `json:"kind"`
	URL     string `json:"url"`
	Repo    string `json:"repo,omitempty"`
	Package string `json:"package,omitempty"`
	Formula string `json:"formula,omitempty"`
}

type toolInstallResponse struct {
	Command        string `json:"command"`
	TagTemplate    string `json:"tag_template,omitempty"`
	AssetTemplate  string `json:"asset_template,omitempty"`
	ChecksumSource string `json:"checksum_source,omitempty"`
}

type toolAssetResponse struct {
	Platform    string `json:"platform"`
	URL         string `json:"url"`
	Filename    string `json:"filename,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
	Format      string `json:"format,omitempty"`
	Entry       string `json:"entry,omitempty"`
	Selected    bool   `json:"selected"`
	NeedsChoice bool   `json:"needs_choice,omitempty"`
}

type toolVersionResponse struct {
	Version      string `json:"version"`
	Tag          string `json:"tag,omitempty"`
	DiscoveredAt string `json:"discovered_at,omitempty"`
	ChecksumOK   bool   `json:"checksum_ok"`
	Desired      bool   `json:"desired"`
}

type toolDetailResponse struct {
	toolSummaryResponse
	Source          toolSourceResponse    `json:"source"`
	Install         toolInstallResponse   `json:"install"`
	Versions        []toolVersionResponse `json:"versions"`
	Assets          []toolAssetResponse   `json:"assets"`
	AssetCandidates []toolAssetResponse   `json:"asset_candidates"`
}

type inventoryResponse struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Version string `json:"version,omitempty"`
	Path    string `json:"path,omitempty"`
	Managed bool   `json:"managed"`
}

type driftResponse struct {
	ToolID           string `json:"tool_id"`
	ToolName         string `json:"tool_name"`
	DesiredVersion   string `json:"desired_version"`
	InstalledVersion string `json:"installed_version,omitempty"`
	Reason           string `json:"reason"`
	Blocked          bool   `json:"blocked,omitempty"`
}

type syncRunResponse struct {
	ID            string  `json:"id"`
	MachineID     string  `json:"machine_id,omitempty"`
	MachineName   string  `json:"machine_name"`
	StartedAt     string  `json:"started_at"`
	FinishedAt    *string `json:"finished_at,omitempty"`
	Status        string  `json:"status"`
	FailureReason string  `json:"failure_reason,omitempty"`
}

type machineResponse struct {
	ID            string              `json:"id"`
	Name          string              `json:"name"`
	Hostname      string              `json:"hostname"`
	OS            string              `json:"os"`
	Arch          string              `json:"arch"`
	ClientVersion string              `json:"client_version"`
	Group         string              `json:"group,omitempty"`
	LastSeenAt    *string             `json:"last_seen_at,omitempty"`
	LastSync      *syncRunResponse    `json:"last_sync,omitempty"`
	Inventory     []inventoryResponse `json:"inventory"`
	Drift         []driftResponse     `json:"drift"`
}

type driftedToolResponse struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	DesiredVersion string `json:"desired_version"`
	Reason         string `json:"reason"`
}

type syncFailureResponse struct {
	MachineID   string `json:"machine_id,omitempty"`
	MachineName string `json:"machine_name"`
	ToolName    string `json:"tool_name,omitempty"`
	Reason      string `json:"reason"`
	At          string `json:"at"`
}

type overviewResponse struct {
	MachineCount       int                   `json:"machine_count"`
	OnlineMachineCount int                   `json:"online_machine_count"`
	DriftedTools       []driftedToolResponse `json:"drifted_tools"`
	RecentFailures     []syncFailureResponse `json:"recent_failures"`
	RecentSyncs        []syncRunResponse     `json:"recent_syncs"`
}

type tokenSummaryResponse struct {
	ID          string  `json:"id"`
	Name        string  `json:"name,omitempty"`
	MachineID   *string `json:"machine_id,omitempty"`
	MachineName string  `json:"machine_name,omitempty"`
	Group       string  `json:"group,omitempty"`
	CreatedAt   string  `json:"created_at"`
	LastUsedAt  *string `json:"last_used_at"`
	RevokedAt   *string `json:"revoked_at"`
	Status      string  `json:"status"`
}

// adminSnapshot holds the machine/inventory view shared by list and summary
// handlers, loaded once per request.
type adminSnapshot struct {
	machines    []store.Machine
	inventory   map[string][]protocol.InventoryItem
	machineName map[string]string
}

func (s *Server) loadSnapshot(ctx context.Context) (*adminSnapshot, error) {
	machines, err := s.store.ListMachines(ctx)
	if err != nil {
		return nil, err
	}
	snap := &adminSnapshot{
		machines:    machines,
		inventory:   make(map[string][]protocol.InventoryItem, len(machines)),
		machineName: make(map[string]string, len(machines)),
	}
	for _, m := range machines {
		items, err := s.store.ListInventory(ctx, m.ID)
		if err != nil {
			return nil, err
		}
		snap.inventory[m.ID] = items
		snap.machineName[m.ID] = m.Name
	}
	return snap, nil
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	snap, err := s.loadSnapshot(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	tools, err := s.store.ListTools(ctx, catalog.KindTool)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := overviewResponse{
		MachineCount:   len(snap.machines),
		DriftedTools:   []driftedToolResponse{},
		RecentFailures: []syncFailureResponse{},
		RecentSyncs:    []syncRunResponse{},
	}
	for _, m := range snap.machines {
		if online(m.LastSeenAt, s.now()) {
			out.OnlineMachineCount++
		}
	}
	for _, tool := range tools {
		if !tool.Enabled || tool.DesiredVersion == "" {
			continue
		}
		for _, m := range snap.machines {
			if !toolTargetsMachine(tool, m) {
				continue
			}
			if d := computeDrift(tool, m, snap.inventory[m.ID], false); d != nil {
				out.DriftedTools = append(out.DriftedTools, driftedToolResponse{
					ID: tool.ID, Name: tool.Name, DesiredVersion: tool.DesiredVersion,
					Reason: m.Name + ": " + d.Reason,
				})
				break
			}
		}
	}
	runs, err := s.store.ListSyncRuns(ctx, 10)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for _, run := range runs {
		view, err := s.syncRunResponse(ctx, run)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		out.RecentSyncs = append(out.RecentSyncs, view)
	}
	for _, run := range runs {
		if len(out.RecentFailures) >= 5 {
			break
		}
		failure, ok, err := s.failureForRun(ctx, run)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if ok {
			out.RecentFailures = append(out.RecentFailures, failure)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func online(lastSeen *string, now time.Time) bool {
	if lastSeen == nil || *lastSeen == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339Nano, *lastSeen)
	if err != nil {
		return false
	}
	return now.Sub(t) <= onlineWindow && now.Sub(t) >= -onlineWindow
}

func (s *Server) syncRunResponse(ctx context.Context, run store.SyncRunView) (syncRunResponse, error) {
	out := syncRunResponse{
		ID:          run.ID,
		MachineID:   run.MachineID,
		MachineName: run.MachineName,
		StartedAt:   run.StartedAt,
		FinishedAt:  run.FinishedAt,
		Status:      mapRunStatus(run.Status),
	}
	if run.Status == "timeout" {
		out.FailureReason = "同步超时"
		return out, nil
	}
	if out.Status != "failed" && out.Status != "partial" {
		return out, nil
	}
	failure, ok, err := s.failureForRun(ctx, run)
	if err != nil {
		return syncRunResponse{}, err
	}
	if ok {
		out.FailureReason = failure.Reason
	}
	return out, nil
}

func (s *Server) failureForRun(ctx context.Context, run store.SyncRunView) (syncFailureResponse, bool, error) {
	results, err := s.store.ListResultsForState(ctx, run.StateID)
	if err != nil {
		return syncFailureResponse{}, false, err
	}
	at := run.StartedAt
	if run.FinishedAt != nil && *run.FinishedAt != "" {
		at = *run.FinishedAt
	}
	for _, res := range results {
		if res.Status == "ok" {
			continue
		}
		reason := strings.TrimSpace(res.Reason)
		if reason == "" {
			reason = res.Status
		}
		return syncFailureResponse{
			MachineID:   run.MachineID,
			MachineName: run.MachineName,
			ToolName:    res.ID,
			Reason:      reason,
			At:          at,
		}, true, nil
	}
	if run.Status == "timeout" {
		return syncFailureResponse{
			MachineID:   run.MachineID,
			MachineName: run.MachineName,
			Reason:      "同步超时",
			At:          at,
		}, true, nil
	}
	return syncFailureResponse{}, false, nil
}

func (s *Server) handleListTools(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	snap, err := s.loadSnapshot(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	tools, err := s.store.ListTools(ctx, catalog.KindTool)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]toolSummaryResponse, 0, len(tools))
	for _, tool := range tools {
		out = append(out, s.toToolSummary(tool, snap))
	}
	writeJSON(w, http.StatusOK, map[string]any{"tools": out})
}

func (s *Server) handleGetTool(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tool, err := s.store.GetTool(ctx, r.PathValue("id"))
	if err != nil {
		s.writeAdminError(w, r, err)
		return
	}
	snap, err := s.loadSnapshot(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	detail, err := s.toToolDetail(ctx, tool, snap)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleCreateTool(w http.ResponseWriter, r *http.Request) {
	var draft discover.Draft
	if err := decodeJSON(w, r, &draft); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	input, err := draftToCreateInput(draft)
	if err != nil {
		s.writeAdminError(w, r, err)
		return
	}
	tool, err := s.store.CreateTool(r.Context(), input, adminActor)
	if err != nil {
		s.writeAdminError(w, r, err)
		return
	}
	snap, err := s.loadSnapshot(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	detail, err := s.toToolDetail(r.Context(), tool, snap)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, detail)
}

type toolPatchRequest struct {
	DesiredVersion *string   `json:"desired_version"`
	Track          *string   `json:"track"`
	Targets        *[]string `json:"targets"`
	AllMachines    *bool     `json:"all_machines"`
	Enabled        *bool     `json:"enabled"`
}

func (s *Server) handlePatchTool(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	tool, err := s.store.GetTool(ctx, id)
	if err != nil {
		s.writeAdminError(w, r, err)
		return
	}
	var req toolPatchRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}

	if req.DesiredVersion != nil && strings.TrimSpace(*req.DesiredVersion) != "" {
		versionNumber := strings.TrimSpace(*req.DesiredVersion)
		version, err := s.store.GetToolVersionByNumber(ctx, id, versionNumber)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeError(w, http.StatusBadRequest, "版本不存在")
				return
			}
			s.internalError(w, r, err)
			return
		}
		rollback := tool.DesiredVersion != "" && catalog.CompareSemver(version.Version, tool.DesiredVersion) < 0
		reason := "manual set from admin"
		if rollback {
			reason = "manual rollback from admin"
		}
		if _, err := s.store.SetDesiredVersionPinned(ctx, id, version.ID, adminActor, reason, rollback); err != nil {
			s.writeAdminError(w, r, err)
			return
		}
	}
	if req.Track != nil {
		if _, err := s.store.SetToolTrack(ctx, id, strings.TrimSpace(*req.Track), adminActor); err != nil {
			s.writeAdminError(w, r, err)
			return
		}
	}

	fields := store.ToolFieldsPatch{Enabled: req.Enabled}
	switch {
	case req.AllMachines != nil && *req.AllMachines:
		fields.Targets = &store.ToolTargets{Mode: "all"}
	case req.Targets != nil:
		fields.Targets = &store.ToolTargets{Mode: "machines", MachineIDs: *req.Targets}
	case req.AllMachines != nil && !*req.AllMachines:
		writeError(w, http.StatusBadRequest, "取消全部机器目标时必须指定目标机器")
		return
	}
	if fields.Targets != nil || fields.Enabled != nil {
		if _, err := s.store.UpdateToolFields(ctx, id, fields, adminActor); err != nil {
			s.writeAdminError(w, r, err)
			return
		}
	}

	updated, err := s.store.GetTool(ctx, id)
	if err != nil {
		s.writeAdminError(w, r, err)
		return
	}
	snap, err := s.loadSnapshot(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	detail, err := s.toToolDetail(ctx, updated, snap)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleDeleteTool(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteTool(r.Context(), r.PathValue("id"), adminActor); err != nil {
		s.writeAdminError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type assetChoiceRequest struct {
	Platform string `json:"platform"`
	URL      string `json:"url"`
}

func (s *Server) handleChooseAsset(w http.ResponseWriter, r *http.Request) {
	var req assetChoiceRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	req.Platform = strings.TrimSpace(req.Platform)
	req.URL = strings.TrimSpace(req.URL)
	if req.Platform == "" || req.URL == "" {
		writeError(w, http.StatusBadRequest, "平台和资产 URL 不能为空")
		return
	}
	tool, err := s.store.ChoosePlatformAsset(r.Context(), r.PathValue("id"), store.AssetChoice{
		Platform: req.Platform,
		URL:      req.URL,
	}, adminActor)
	if err != nil {
		s.writeAdminError(w, r, err)
		return
	}
	snap, err := s.loadSnapshot(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	detail, err := s.toToolDetail(r.Context(), tool, snap)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleCheckTool(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	if _, err := s.store.GetTool(ctx, id); err != nil {
		s.writeAdminError(w, r, err)
		return
	}
	switch {
	case s.scheduler != nil:
		if err := s.scheduler.CheckTool(ctx, id); err != nil {
			s.writeCheckError(w, r, err)
			return
		}
	case s.checker != nil:
		if err := s.checker.CheckTool(ctx, id); err != nil {
			s.writeCheckError(w, r, err)
			return
		}
	default:
		writeError(w, http.StatusServiceUnavailable, "版本检查未启用")
		return
	}
	tool, err := s.store.GetTool(ctx, id)
	if err != nil {
		s.writeAdminError(w, r, err)
		return
	}
	snap, err := s.loadSnapshot(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	detail, err := s.toToolDetail(ctx, tool, snap)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) writeCheckError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, scheduler.ErrBusy):
		writeError(w, http.StatusConflict, "该工具正在检查中")
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "工具不存在")
	default:
		writeError(w, http.StatusBadGateway, "检查上游失败: "+err.Error())
	}
}

type discoverRequest struct {
	URL string `json:"url"`
}

func (s *Server) handleDiscover(w http.ResponseWriter, r *http.Request) {
	var req discoverRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	req.URL = strings.TrimSpace(req.URL)
	if req.URL == "" {
		writeError(w, http.StatusBadRequest, "请填写 URL")
		return
	}
	if s.discoverer == nil {
		writeError(w, http.StatusServiceUnavailable, "识别服务未启用")
		return
	}
	draft, err := s.discoverer.Discover(r.Context(), req.URL)
	if err != nil {
		switch {
		case errors.Is(err, discover.ErrInvalidURL), errors.Is(err, discover.ErrBlockedURL):
			writeError(w, http.StatusBadRequest, err.Error())
		default:
			writeError(w, http.StatusBadGateway, "识别失败: "+err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, draft)
}

func (s *Server) handleListMachines(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	snap, err := s.loadSnapshot(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	tools, err := s.store.ListTools(ctx, catalog.KindTool)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]machineResponse, 0, len(snap.machines))
	for _, m := range snap.machines {
		resp := machineResponse{
			ID:            m.ID,
			Name:          m.Name,
			Hostname:      m.Hostname,
			OS:            m.OS,
			Arch:          m.Arch,
			ClientVersion: m.ClientVersion,
			Group:         m.Group,
			LastSeenAt:    m.LastSeenAt,
			Inventory:     make([]inventoryResponse, 0, len(snap.inventory[m.ID])),
			Drift:         []driftResponse{},
		}
		for _, item := range snap.inventory[m.ID] {
			resp.Inventory = append(resp.Inventory, inventoryResponse{
				Kind: item.Kind, ID: item.ID, Version: item.Version, Path: item.Path, Managed: item.Managed,
			})
		}
		for _, tool := range tools {
			if !tool.Enabled || tool.DesiredVersion == "" || !toolTargetsMachine(tool, m) {
				continue
			}
			blocked := false
			if tool.DesiredVersionID != nil {
				if version, err := s.store.GetToolVersion(ctx, *tool.DesiredVersionID); err == nil {
					target := catalog.BuildTarget(tool.ID, tool.Install, version.CatalogView(), catalog.Platform{OS: m.OS, Arch: m.Arch})
					blocked = target.Blocked != ""
				}
			}
			if d := computeDrift(tool, m, snap.inventory[m.ID], blocked); d != nil {
				resp.Drift = append(resp.Drift, driftResponse{
					ToolID: d.ToolID, ToolName: d.ToolName, DesiredVersion: d.DesiredVersion,
					InstalledVersion: d.InstalledVersion, Reason: d.Reason, Blocked: d.Blocked,
				})
			}
		}
		run, found, err := s.store.LatestSyncRun(ctx, m.ID)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if found {
			view, err := s.syncRunResponse(ctx, run)
			if err != nil {
				s.internalError(w, r, err)
				return
			}
			resp.LastSync = &view
		}
		out = append(out, resp)
	}
	writeJSON(w, http.StatusOK, map[string]any{"machines": out})
}

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request) {
	tokens, err := s.store.ListDeviceTokens(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]tokenSummaryResponse, 0, len(tokens))
	for _, tok := range tokens {
		out = append(out, toTokenSummary(tok))
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": out})
}

type createTokenRequest struct {
	Name  string `json:"name"`
	Group string `json:"group"`
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	var req createTokenRequest
	if err := decodeOptionalJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Group = strings.TrimSpace(req.Group)
	if len(req.Name) > 100 || len(req.Group) > 100 {
		writeError(w, http.StatusBadRequest, "名称或分组过长")
		return
	}
	plain, hash, prefix := auth.NewDeviceToken()
	tok, err := s.store.CreateDeviceToken(r.Context(), store.DeviceTokenInput{
		ID: store.NewDeviceTokenID(), Hash: hash, Prefix: prefix, Name: req.Name, Group: req.Group,
	}, adminActor)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"token":  toTokenSummary(tok),
		"secret": plain,
	})
}

func (s *Server) handleRevokeToken(w http.ResponseWriter, r *http.Request) {
	if err := s.store.RevokeDeviceToken(r.Context(), r.PathValue("id"), adminActor); err != nil {
		s.writeAdminError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func toTokenSummary(tok store.DeviceToken) tokenSummaryResponse {
	out := tokenSummaryResponse{
		ID:          tok.ID,
		Name:        tok.Name,
		MachineID:   tok.MachineID,
		MachineName: tok.MachineName,
		Group:       tok.Group,
		CreatedAt:   tok.CreatedAt,
		LastUsedAt:  tok.LastUsedAt,
		RevokedAt:   tok.RevokedAt,
		Status:      "active",
	}
	if tok.RevokedAt != nil {
		out.Status = "revoked"
	}
	return out
}

func (s *Server) writeAdminError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "资源不存在")
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, store.ErrInvalid), errors.Is(err, errInvalidDraft):
		writeError(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), errInvalidDraft.Error()+": "))
	default:
		s.internalError(w, r, err)
	}
}

func (s *Server) toToolSummary(tool store.Tool, snap *adminSnapshot) toolSummaryResponse {
	targets := []string{}
	switch tool.TargetMode {
	case "machines":
		for _, id := range tool.TargetMachineIDs {
			if name, ok := snap.machineName[id]; ok {
				targets = append(targets, name)
			} else {
				targets = append(targets, id)
			}
		}
	case "groups":
		targets = append(targets, tool.TargetGroupIDs...)
	}
	status, reason := s.toolStatus(tool, snap)
	return toolSummaryResponse{
		ID:             tool.ID,
		Name:           tool.Name,
		Driver:         tool.Driver,
		DesiredVersion: tool.DesiredVersion,
		LatestVersion:  tool.LatestVersion,
		Track:          tool.Track,
		Targets:        targets,
		AllMachines:    tool.TargetMode == "all",
		LastCheckedAt:  tool.LastCheckedAt,
		Status:         status,
		StatusReason:   reason,
		Enabled:        tool.Enabled,
	}
}

func (s *Server) toolStatus(tool store.Tool, snap *adminSnapshot) (string, string) {
	if tool.LatestStatus == "blocked" {
		reason := tool.LatestBlockReason
		if reason == "" {
			reason = "最新版本缺少目标平台资产或校验值"
		}
		return "blocked", reason
	}
	if tool.LastCheckStatus == "error" {
		return "error", tool.LastCheckError
	}
	if tool.Enabled && tool.DesiredVersion != "" {
		for _, m := range snap.machines {
			if !toolTargetsMachine(tool, m) {
				continue
			}
			if d := computeDrift(tool, m, snap.inventory[m.ID], false); d != nil {
				return "drift", d.Reason
			}
		}
	}
	return "ok", ""
}

func (s *Server) toToolDetail(ctx context.Context, tool store.Tool, snap *adminSnapshot) (toolDetailResponse, error) {
	versions, err := s.store.ListToolVersions(ctx, tool.ID)
	if err != nil {
		return toolDetailResponse{}, err
	}
	out := toolDetailResponse{
		toolSummaryResponse: s.toToolSummary(tool, snap),
		Source: toolSourceResponse{
			Kind:    sourceKind(tool.Source.Type),
			URL:     tool.Source.URL,
			Repo:    tool.Source.Repo,
			Package: tool.Source.Package,
			Formula: tool.Source.Formula,
		},
		Install: toolInstallResponse{
			Command:        tool.Install.Command,
			TagTemplate:    tool.Install.TagTemplate,
			AssetTemplate:  tool.Install.AssetTemplate,
			ChecksumSource: tool.Install.Checksum,
		},
		Versions:        make([]toolVersionResponse, 0, len(versions)),
		Assets:          []toolAssetResponse{},
		AssetCandidates: []toolAssetResponse{},
	}
	var desiredVersion *store.ToolVersion
	for i := range versions {
		v := versions[i]
		out.Versions = append(out.Versions, toolVersionResponse{
			Version:      v.Version,
			Tag:          v.UpstreamTag,
			DiscoveredAt: v.DiscoveredAt,
			ChecksumOK:   v.Status != "blocked",
			Desired:      v.Version == tool.DesiredVersion && tool.DesiredVersion != "",
		})
		if v.Version == tool.DesiredVersion && desiredVersion == nil {
			desiredVersion = &versions[i]
		}
	}
	if desiredVersion == nil && len(versions) > 0 {
		desiredVersion = &versions[0]
	}
	selectedKeys := map[string]struct{}{}
	if desiredVersion != nil {
		for _, a := range desiredVersion.Assets {
			key := a.OS + "/" + a.Arch + "\x00" + a.URL
			selectedKeys[key] = struct{}{}
			out.Assets = append(out.Assets, toolAssetResponse{
				Platform:    a.OS + "/" + a.Arch,
				URL:         a.URL,
				Filename:    a.Filename,
				SHA256:      a.SHA256,
				Format:      a.Format,
				Entry:       a.Entry,
				Selected:    true,
				NeedsChoice: a.NeedsChoice,
			})
		}
		seenCandidates := map[string]struct{}{}
		for _, a := range desiredVersion.Candidates {
			key := a.OS + "/" + a.Arch + "\x00" + a.URL
			if _, exists := seenCandidates[key]; exists {
				continue
			}
			seenCandidates[key] = struct{}{}
			_, selected := selectedKeys[key]
			out.AssetCandidates = append(out.AssetCandidates, toolAssetResponse{
				Platform:    a.OS + "/" + a.Arch,
				URL:         a.URL,
				Filename:    a.Filename,
				SHA256:      a.SHA256,
				Format:      a.Format,
				Entry:       a.Entry,
				Selected:    selected,
				NeedsChoice: a.NeedsChoice,
			})
		}
		for _, a := range desiredVersion.Assets {
			key := a.OS + "/" + a.Arch + "\x00" + a.URL
			if _, exists := seenCandidates[key]; exists {
				continue
			}
			seenCandidates[key] = struct{}{}
			out.AssetCandidates = append(out.AssetCandidates, toolAssetResponse{
				Platform:    a.OS + "/" + a.Arch,
				URL:         a.URL,
				Filename:    a.Filename,
				SHA256:      a.SHA256,
				Format:      a.Format,
				Entry:       a.Entry,
				Selected:    true,
				NeedsChoice: a.NeedsChoice,
			})
		}
	}
	return out, nil
}

func sourceKind(t string) string {
	switch t {
	case "github_release", "github":
		return "github"
	default:
		return t
	}
}

func toolTargetsMachine(tool store.Tool, m store.Machine) bool {
	switch tool.TargetMode {
	case "all":
		return true
	case "machines":
		for _, id := range tool.TargetMachineIDs {
			if id == m.ID || id == m.Name {
				return true
			}
		}
		return false
	case "groups":
		if m.Group == "" {
			return false
		}
		for _, g := range tool.TargetGroupIDs {
			if g == m.Group {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func computeDrift(tool store.Tool, m store.Machine, inventory []protocol.InventoryItem, blocked bool) *driftResponse {
	if tool.DesiredVersion == "" {
		return nil
	}
	installed := ""
	for _, item := range inventory {
		if item.Kind == "tool" && item.ID == tool.ID {
			installed = item.Version
			break
		}
	}
	if sameVersion(installed, tool.DesiredVersion) {
		return nil
	}
	reason := fmt.Sprintf("未安装（期望版本 %s）", tool.DesiredVersion)
	if installed != "" {
		reason = fmt.Sprintf("期望版本 %s，机器实际 %s", tool.DesiredVersion, installed)
	}
	return &driftResponse{
		ToolID:           tool.ID,
		ToolName:         tool.Name,
		DesiredVersion:   tool.DesiredVersion,
		InstalledVersion: installed,
		Reason:           reason,
		Blocked:          blocked,
	}
}

// draftToCreateInput validates an admin-edited discover draft and converts it
// into the store's structured tool description.
func draftToCreateInput(draft discover.Draft) (store.CreateToolInput, error) {
	driver := strings.TrimSpace(draft.Driver)
	switch driver {
	case protocol.DriverRelease, protocol.DriverNPM, protocol.DriverBrew:
	default:
		return store.CreateToolInput{}, fmt.Errorf("%w: 不支持的安装方式 %q", errInvalidDraft, driver)
	}
	track := strings.TrimSpace(draft.Track)
	if track == "" {
		track = catalog.TrackLatest
	}
	if track != catalog.TrackLatest && track != catalog.TrackPinned {
		return store.CreateToolInput{}, fmt.Errorf("%w: 不支持的版本策略 %q", errInvalidDraft, track)
	}
	version := strings.TrimSpace(draft.LatestVersion)
	if track == catalog.TrackPinned && strings.TrimSpace(draft.PinnedVersion) != "" {
		version = strings.TrimSpace(draft.PinnedVersion)
	}
	if version == "" {
		return store.CreateToolInput{}, fmt.Errorf("%w: 缺少版本号", errInvalidDraft)
	}
	if _, ok := catalog.ParseSemver(version); !ok {
		return store.CreateToolInput{}, fmt.Errorf("%w: 版本号不是合法 semver: %q", errInvalidDraft, version)
	}
	command := strings.TrimSpace(draft.Command)
	if command == "" {
		return store.CreateToolInput{}, fmt.Errorf("%w: 命令名不能为空", errInvalidDraft)
	}
	source := catalog.Source{URL: strings.TrimSpace(draft.URL)}
	install := catalog.InstallDesc{
		Driver:        driver,
		Command:       command,
		TagTemplate:   strings.TrimSpace(draft.TagTemplate),
		AssetTemplate: strings.TrimSpace(draft.AssetTemplate),
		Checksum:      strings.TrimSpace(draft.ChecksumSource),
	}
	versionView := catalog.VersionView{Version: version}
	var assets []store.AssetInput
	var candidates []store.AssetInput
	switch driver {
	case protocol.DriverRelease:
		source.Type = "github_release"
		source.Repo = strings.TrimSpace(draft.Source)
		if source.Repo == "" {
			return store.CreateToolInput{}, fmt.Errorf("%w: release 来源缺少仓库", errInvalidDraft)
		}
		install.Dir = "/usr/local/bin"
		seenCandidates := map[string]struct{}{}
		for _, asset := range draft.Assets {
			osName, archName, ok := splitPlatform(asset.Platform)
			if !ok {
				if asset.Selected {
					return store.CreateToolInput{}, fmt.Errorf("%w: 资产平台格式应为 os/arch: %q", errInvalidDraft, asset.Platform)
				}
				continue
			}
			sha := strings.ToLower(strings.TrimSpace(asset.SHA256))
			if asset.Selected && !catalog.ValidSHA256(sha) {
				return store.CreateToolInput{}, fmt.Errorf("%w: 选中的资产 %s 缺少有效 sha256", errInvalidDraft, assetFilenameOrPlatform(asset))
			}
			assetURL := strings.TrimSpace(asset.URL)
			if !validHTTPURL(assetURL) {
				if asset.Selected {
					return store.CreateToolInput{}, fmt.Errorf("%w: 选中的资产 %s URL 无效", errInvalidDraft, assetFilenameOrPlatform(asset))
				}
				continue
			}
			format := assetFormatFromFilename(asset.Filename)
			candidate := store.AssetInput{
				OS: osName, Arch: archName, URL: assetURL, Filename: strings.TrimSpace(asset.Filename),
				SHA256: sha, Format: format, NeedsChoice: asset.NeedsChoice,
			}
			key := osName + "/" + archName + "\x00" + assetURL
			if _, exists := seenCandidates[key]; !exists {
				seenCandidates[key] = struct{}{}
				candidates = append(candidates, candidate)
			}
			if !asset.Selected {
				continue
			}
			assets = append(assets, candidate)
			versionView.Assets = append(versionView.Assets, catalog.AssetView{
				OS: osName, Arch: archName, URL: assetURL, Filename: strings.TrimSpace(asset.Filename),
				SHA256: sha, Format: format,
			})
		}
		if len(assets) == 0 {
			return store.CreateToolInput{}, fmt.Errorf("%w: 至少选择一个平台资产", errInvalidDraft)
		}
		if len(candidates) == 0 {
			candidates = append(candidates, assets...)
		}
	case protocol.DriverNPM:
		source.Type = "npm"
		source.Package = strings.TrimSpace(draft.Source)
		if !catalog.ValidPackageName(source.Package) {
			return store.CreateToolInput{}, fmt.Errorf("%w: npm 包名无效: %q", errInvalidDraft, source.Package)
		}
		install.Package = source.Package
	case protocol.DriverBrew:
		source.Type = "brew"
		source.Formula = strings.TrimSpace(draft.Source)
		if source.Formula == "" {
			return store.CreateToolInput{}, fmt.Errorf("%w: brew formula 不能为空", errInvalidDraft)
		}
		install.Formula = source.Formula
	}
	if ready, reason := catalog.VersionReady(install, versionView, nil); !ready {
		return store.CreateToolInput{}, fmt.Errorf("%w: %s", errInvalidDraft, reason)
	}
	targets := store.ToolTargets{Mode: "all"}
	if !draft.AllMachines {
		targets = store.ToolTargets{Mode: "machines", MachineIDs: draft.Targets}
	}
	upstreamURL := strings.TrimSpace(draft.URL)
	if upstreamURL == "" {
		upstreamURL = "https://github.com/" + source.Repo
	}
	return store.CreateToolInput{
		Kind:    catalog.KindTool,
		Name:    toolNameFromDraft(command, draft.Source),
		Driver:  driver,
		Source:  source,
		Install: install,
		Track:   track,
		Channel: catalog.ChannelStable,
		Enabled: true,
		Targets: targets,
		Version: store.ToolVersionInput{
			Version:     version,
			UpstreamTag: tagFromTemplate(draft.TagTemplate, version),
			UpstreamURL: upstreamURL,
			Status:      "ready",
			Assets:      assets,
			Candidates:  candidates,
		},
		SetDesired: true,
	}, nil
}

func assetFilenameOrPlatform(asset discover.DraftAsset) string {
	if name := strings.TrimSpace(asset.Filename); name != "" {
		return name
	}
	return asset.Platform
}

func splitPlatform(raw string) (string, string, bool) {
	parts := strings.SplitN(strings.TrimSpace(raw), "/", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	osName := strings.ToLower(strings.TrimSpace(parts[0]))
	arch := strings.ToLower(strings.TrimSpace(parts[1]))
	if osName == "" || arch == "" {
		return "", "", false
	}
	return osName, arch, true
}

func validHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func assetFormatFromFilename(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, ext := range []string{"tar.gz", "tgz", "tar.xz", "txz", "tar.bz2", "zip", "gz", "xz", "bz2"} {
		if strings.HasSuffix(lower, "."+ext) {
			return ext
		}
	}
	return ""
}

func tagFromTemplate(template, version string) string {
	template = strings.TrimSpace(template)
	if template == "" {
		return ""
	}
	return strings.ReplaceAll(template, "$VERSION", version)
}

func toolNameFromDraft(command, source string) string {
	candidates := []string{strings.TrimSpace(command)}
	if idx := strings.LastIndex(source, "/"); idx >= 0 {
		candidates = append(candidates, source[idx+1:])
	} else {
		candidates = append(candidates, source)
	}
	for _, c := range candidates {
		c = strings.ToLower(strings.TrimSpace(c))
		c = strings.TrimSuffix(c, ".git")
		c = strings.TrimPrefix(c, "@")
		if store.ValidToolName(c) {
			return c
		}
	}
	return strings.ToLower(strings.TrimSpace(command))
}
