package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/yujinping/ces/ces-server/internal/checker"
	"github.com/yujinping/ces/ces-server/internal/discover"
	"github.com/yujinping/ces/ces-server/internal/scheduler"
	"github.com/yujinping/ces/ces-server/internal/store"
)

type Config struct {
	PublicURL     string
	SecureCookies bool
	SessionTTL    time.Duration
	StaticFS      fs.FS
	Logger        *slog.Logger
}

type Dependencies struct {
	Store      *store.Store
	Checker    *checker.Checker
	Scheduler  *scheduler.Service
	Discoverer *discover.Discoverer
	Now        func() time.Time
}

type Server struct {
	store      *store.Store
	checker    *checker.Checker
	scheduler  *scheduler.Service
	discoverer *discover.Discoverer
	cfg        Config
	now        func() time.Time
	logger     *slog.Logger
}

func New(deps Dependencies, cfg Config) *Server {
	now := deps.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = 12 * time.Hour
	}
	return &Server{
		store:      deps.Store,
		checker:    deps.Checker,
		scheduler:  deps.Scheduler,
		discoverer: deps.Discoverer,
		cfg:        cfg,
		now:        now,
		logger:     logger,
	}
}

// Handler returns the root HTTP handler with all device, admin and static
// routes registered.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)

	// Device API (bearer device token).
	mux.HandleFunc("POST /api/v1/sync", s.handleSync)
	mux.HandleFunc("POST /api/v1/sync/report", s.handleReport)

	// Admin auth (token login, cookie session, CSRF for mutations).
	mux.HandleFunc("POST /api/admin/login", s.handleLogin)
	mux.Handle("GET /api/admin/session", s.admin(s.handleSession))
	mux.Handle("POST /api/admin/logout", s.admin(s.handleLogout))

	// Admin API.
	mux.Handle("GET /api/admin/overview", s.admin(s.handleOverview))
	mux.Handle("GET /api/admin/tools", s.admin(s.handleListTools))
	mux.Handle("POST /api/admin/tools", s.admin(s.handleCreateTool))
	mux.Handle("GET /api/admin/tools/{id}", s.admin(s.handleGetTool))
	mux.Handle("PATCH /api/admin/tools/{id}", s.admin(s.handlePatchTool))
	mux.Handle("POST /api/admin/tools/{id}/asset-choice", s.admin(s.handleChooseAsset))
	mux.Handle("DELETE /api/admin/tools/{id}", s.admin(s.handleDeleteTool))
	mux.Handle("POST /api/admin/tools/{id}/check", s.admin(s.handleCheckTool))
	mux.Handle("POST /api/admin/discover", s.admin(s.handleDiscover))
	mux.Handle("GET /api/admin/machines", s.admin(s.handleListMachines))
	mux.Handle("GET /api/admin/tokens", s.admin(s.handleListTokens))
	mux.Handle("POST /api/admin/tokens", s.admin(s.handleCreateToken))
	mux.Handle("DELETE /api/admin/tokens/{id}", s.admin(s.handleRevokeToken))

	mux.HandleFunc("/", s.handleStatic)
	return mux
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "version": 1})
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, http.StatusNotFound, "接口不存在")
		return
	}
	if s.cfg.StaticFS == nil {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	clean := path.Clean("/" + r.URL.Path)
	rel := strings.TrimPrefix(clean, "/")
	if rel == "" || rel == "." {
		rel = "index.html"
	}
	if f, err := s.cfg.StaticFS.Open(rel); err == nil {
		_ = f.Close()
		http.FileServerFS(s.cfg.StaticFS).ServeHTTP(w, r)
		return
	}
	data, err := fs.ReadFile(s.cfg.StaticFS, "index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if payload == nil {
		return
	}
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

var errEmptyBody = errors.New("request body is empty")

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return errEmptyBody
		}
		return err
	}
	return nil
}

// decodeOptionalJSON accepts an empty body as an empty request.
func decodeOptionalJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	if err := decodeJSON(w, r, dst); err != nil && !errors.Is(err, errEmptyBody) {
		return err
	}
	return nil
}

func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.logger.Error("internal error", "path", r.URL.Path, "err", err)
	writeError(w, http.StatusInternalServerError, "服务器内部错误")
}
