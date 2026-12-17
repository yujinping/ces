package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/yujinping/ces/ces-server/internal/auth"
	"github.com/yujinping/ces/ces-server/internal/catalog"
	"github.com/yujinping/ces/ces-server/internal/store"
	"github.com/yujinping/ces/internal/protocol"
)

const clientToolID = "client:ces"

// authenticateDevice resolves the bearer device token. It writes the error
// response and returns false when authentication fails.
func (s *Server) authenticateDevice(w http.ResponseWriter, r *http.Request) (store.DeviceToken, bool) {
	token := bearerToken(r)
	if token == "" {
		writeError(w, http.StatusUnauthorized, "缺少设备 token")
		return store.DeviceToken{}, false
	}
	tok, err := s.store.AuthenticateDeviceToken(r.Context(), auth.HashToken(token))
	if err != nil {
		switch {
		case errors.Is(err, store.ErrTokenRevoked):
			writeError(w, http.StatusUnauthorized, "设备 token 已吊销")
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusUnauthorized, "设备 token 无效")
		default:
			s.internalError(w, r, err)
		}
		return store.DeviceToken{}, false
	}
	return tok, true
}

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	tok, ok := s.authenticateDevice(w, r)
	if !ok {
		return
	}
	var req protocol.SyncRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := req.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx := r.Context()

	if req.DryRun {
		// Dry-run is read-only: never register a machine or persist a state.
		virtual := store.Machine{
			Name:          req.Machine.Name,
			Hostname:      req.Machine.Hostname,
			OS:            req.Machine.OS,
			Arch:          req.Machine.Arch,
			ClientVersion: req.Machine.ClientVersion,
			Group:         tok.Group,
		}
		if tok.MachineID != nil {
			if m, err := s.store.GetMachine(ctx, *tok.MachineID); err == nil {
				virtual = m
			} else if !errors.Is(err, store.ErrNotFound) {
				s.internalError(w, r, err)
				return
			}
		}
		resp, err := s.buildSyncResponse(ctx, virtual, catalog.Platform{OS: req.Machine.OS, Arch: req.Machine.Arch}, "", true)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}

	machine, err := s.store.ResolveMachineForSync(ctx, tok.ID, req.Machine)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrInstallIDConflict):
			writeError(w, http.StatusConflict, "install_id 与已绑定机器不一致；请吊销旧 token 并为新机器创建 token")
		case errors.Is(err, store.ErrTokenRevoked):
			writeError(w, http.StatusUnauthorized, "设备 token 已吊销")
		case errors.Is(err, store.ErrInvalid):
			writeError(w, http.StatusBadRequest, "机器信息不完整")
		default:
			s.internalError(w, r, err)
		}
		return
	}

	stateID := store.NewStateID()
	resp, err := s.buildSyncResponse(ctx, machine, catalog.Platform{OS: machine.OS, Arch: machine.Arch}, stateID, false)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	payload, err := json.Marshal(resp)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if _, err := s.store.CreateDesiredState(ctx, stateID, machine.ID, payload, req.Inventory); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// buildSyncResponse assembles the full desired state for a machine. Empty
// stateID is used for dry-run responses.
func (s *Server) buildSyncResponse(ctx context.Context, machine store.Machine, platform catalog.Platform, stateID string, dryRun bool) (protocol.SyncResponse, error) {
	tools, err := s.store.ToolsTargetingMachine(ctx, machine, catalog.KindTool)
	if err != nil {
		return protocol.SyncResponse{}, err
	}
	resp := protocol.SyncResponse{
		APIVersion: protocol.APIVersion,
		StateID:    stateID,
		Tools:      make([]protocol.ToolTarget, 0, len(tools)),
	}
	for _, tool := range tools {
		if tool.DesiredVersionID == nil {
			continue
		}
		version, err := s.store.GetToolVersion(ctx, *tool.DesiredVersionID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return protocol.SyncResponse{}, err
		}
		resp.Tools = append(resp.Tools, catalog.BuildTarget(tool.ID, tool.Install, version.CatalogView(), platform))
	}
	clientUpdate, err := s.buildClientUpdate(ctx, machine, platform)
	if err != nil {
		return protocol.SyncResponse{}, err
	}
	resp.ClientUpdate = clientUpdate
	if err := resp.Validate(dryRun); err != nil {
		return protocol.SyncResponse{}, err
	}
	return resp, nil
}

func (s *Server) buildClientUpdate(ctx context.Context, machine store.Machine, platform catalog.Platform) (*protocol.ClientUpdate, error) {
	tool, err := s.store.GetTool(ctx, clientToolID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !tool.Enabled || tool.DesiredVersionID == nil {
		return nil, nil
	}
	version, err := s.store.GetToolVersion(ctx, *tool.DesiredVersionID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	target := catalog.BuildTarget(tool.ID, tool.Install, version.CatalogView(), platform)
	if target.Blocked != "" || target.Install.Release == nil {
		return nil, nil
	}
	if sameVersion(machine.ClientVersion, version.Version) {
		return nil, nil
	}
	return &protocol.ClientUpdate{
		Version:  version.Version,
		Artifact: target.Install.Release.Artifact,
		Command:  target.Install.Release.Command,
	}, nil
}

func sameVersion(a, b string) bool {
	normalize := func(v string) string {
		return strings.TrimPrefix(strings.TrimSpace(v), "v")
	}
	return normalize(a) != "" && normalize(a) == normalize(b)
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	tok, ok := s.authenticateDevice(w, r)
	if !ok {
		return
	}
	var req protocol.SyncReportRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := req.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if tok.MachineID == nil {
		writeError(w, http.StatusForbidden, "token 尚未绑定机器")
		return
	}
	outcome, err := s.store.RecordReport(r.Context(), req.StateID, *tok.MachineID, req.Results)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "同步状态不存在")
		case errors.Is(err, store.ErrForbidden):
			writeError(w, http.StatusForbidden, "无权回报其他机器的同步状态")
		default:
			s.internalError(w, r, err)
		}
		return
	}
	status := ""
	if outcome.RunStatus != "" {
		status = mapRunStatus(outcome.RunStatus)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"state_id": req.StateID,
		"accepted": outcome.Accepted,
		"current":  outcome.Current,
		"status":   status,
	})
}

// mapRunStatus translates persisted run statuses to the admin UI vocabulary.
func mapRunStatus(status string) string {
	switch status {
	case "succeeded":
		return "ok"
	case "pending":
		return "running"
	case "timeout":
		return "failed"
	case "failed", "partial", "blocked", "ok", "running":
		return status
	default:
		return status
	}
}
