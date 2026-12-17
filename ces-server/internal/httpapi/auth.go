package httpapi

import (
	"crypto/subtle"
	"net/http"
	"strings"
	"time"

	"github.com/yujinping/ces/ces-server/internal/auth"
	"github.com/yujinping/ces/ces-server/internal/store"
)

const (
	sessionCookieName = "ces_session"
	csrfCookieName    = "ces_csrf"
)

type loginRequest struct {
	Token string `json:"token"`
}

// admin wraps a handler with session authentication and CSRF verification for
// mutating requests.
func (s *Server) admin(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, ok := s.currentSession(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "未登录或会话已过期")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			csrf := r.Header.Get("X-CSRF-Token")
			if csrf == "" || subtle.ConstantTimeCompare([]byte(csrf), []byte(sess.CSRF)) != 1 {
				writeError(w, http.StatusForbidden, "CSRF 校验失败")
				return
			}
		}
		next(w, r)
	})
}

func (s *Server) currentSession(r *http.Request) (store.Session, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		return store.Session{}, false
	}
	sess, ok, err := s.store.GetSession(r.Context(), auth.HashToken(cookie.Value))
	if err != nil || !ok {
		return store.Session{}, false
	}
	exp, err := time.Parse(time.RFC3339Nano, sess.ExpiresAt)
	if err != nil || !s.now().Before(exp) {
		_ = s.store.DeleteSession(r.Context(), sess.SessionHash)
		return store.Session{}, false
	}
	_ = s.store.TouchSession(r.Context(), sess.SessionHash)
	return sess, true
}

func (s *Server) cookieSecure(r *http.Request) bool {
	if s.cfg.SecureCookies || r.TLS != nil {
		return true
	}
	return strings.HasPrefix(strings.ToLower(s.cfg.PublicURL), "https://")
}

func (s *Server) setSessionCookies(w http.ResponseWriter, r *http.Request, sessionID, csrf string, expires time.Time) {
	secure := s.cookieSecure(r)
	maxAge := int(time.Until(expires).Seconds())
	if maxAge <= 0 {
		maxAge = int(s.cfg.SessionTTL.Seconds())
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    sessionID,
		Path:     "/",
		Expires:  expires,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     csrfCookieName,
		Value:    csrf,
		Path:     "/",
		Expires:  expires,
		MaxAge:   maxAge,
		HttpOnly: false,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) clearSessionCookies(w http.ResponseWriter, r *http.Request) {
	secure := s.cookieSecure(r)
	for _, name := range []string{sessionCookieName, csrfCookieName} {
		http.SetCookie(w, &http.Cookie{
			Name:     name,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			Expires:  time.Unix(0, 0),
			HttpOnly: name == sessionCookieName,
			Secure:   secure,
			SameSite: http.SameSiteLaxMode,
		})
	}
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	req.Token = strings.TrimSpace(req.Token)
	if req.Token == "" {
		writeError(w, http.StatusUnauthorized, "管理员 token 无效")
		return
	}
	stored, ok, err := s.store.AdminTokenHash(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !ok || stored == "" {
		writeError(w, http.StatusUnauthorized, "管理员 token 未配置，请先运行 ces-server init")
		return
	}
	hash := auth.HashToken(req.Token)
	if subtle.ConstantTimeCompare([]byte(hash), []byte(stored)) != 1 {
		writeError(w, http.StatusUnauthorized, "管理员 token 无效")
		return
	}
	sessionID := auth.NewSessionToken()
	csrf := auth.NewCSRFToken()
	expires := s.now().Add(s.cfg.SessionTTL)
	// Opportunistically drop expired sessions.
	_ = s.store.DeleteExpiredSessions(r.Context(), s.now().Format(time.RFC3339Nano))
	if err := s.store.CreateSession(r.Context(), auth.HashToken(sessionID), csrf, expires.Format(time.RFC3339Nano)); err != nil {
		s.internalError(w, r, err)
		return
	}
	_ = s.store.AddAudit(r.Context(), "admin", "admin.login", "admin", "admin", "administrator logged in", nil)
	s.setSessionCookies(w, r, sessionID, csrf, expires)
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": true, "csrf_token": csrf})
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.currentSession(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "未登录或会话已过期")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": true, "csrf_token": sess.CSRF})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookieName); err == nil && cookie.Value != "" {
		_ = s.store.DeleteSession(r.Context(), auth.HashToken(cookie.Value))
	}
	_ = s.store.AddAudit(r.Context(), "admin", "admin.logout", "admin", "admin", "administrator logged out", nil)
	s.clearSessionCookies(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func bearerToken(r *http.Request) string {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if header == "" {
		return ""
	}
	parts := strings.SplitN(header, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	return strings.TrimSpace(parts[1])
}
