package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestAdminSessionRequiresLogin(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(http.MethodGet, "/api/admin/session", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("session without cookie status = %d, want 401", rec.Code)
	}
	rec = env.do(http.MethodGet, "/api/admin/overview", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("overview without cookie status = %d, want 401", rec.Code)
	}
}

func TestDeviceTokenCannotAccessAdminAPI(t *testing.T) {
	env := newTestEnv(t)
	_, plain := env.createDeviceToken("mbp", "")
	rec := env.do(http.MethodGet, "/api/admin/tools", nil, bearer(plain))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("device token on admin API status = %d, want 401", rec.Code)
	}
	rec = env.do(http.MethodPost, "/api/admin/discover", map[string]string{"url": "https://github.com/openai/codex"}, bearer(plain))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("device token on discover status = %d, want 401", rec.Code)
	}
}

func TestAdminLoginRejectsWrongToken(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(http.MethodPost, "/api/admin/login", map[string]string{"token": "wrong"}, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("login with wrong token = %d, want 401", rec.Code)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatalf("wrong login must not set cookies")
	}
}

func TestAdminLoginSetsCookiesAndSession(t *testing.T) {
	env := newTestEnv(t)
	cookies, csrf := env.login()
	var sessionCookie, csrfCookie *http.Cookie
	for _, c := range cookies {
		switch c.Name {
		case sessionCookieName:
			sessionCookie = c
		case csrfCookieName:
			csrfCookie = c
		}
	}
	if sessionCookie == nil || csrfCookie == nil {
		t.Fatalf("expected session and csrf cookies, got %v", cookies)
	}
	if !sessionCookie.HttpOnly {
		t.Fatal("session cookie must be HttpOnly")
	}
	if csrfCookie.HttpOnly {
		t.Fatal("csrf cookie must be readable by JS")
	}
	if sessionCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("session SameSite = %v, want Lax", sessionCookie.SameSite)
	}

	rec := env.adminDo(http.MethodGet, "/api/admin/session", nil, cookies, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("session status = %d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeMap(t, rec)
	if body["authenticated"] != true || body["csrf_token"] != csrf {
		t.Fatalf("session body = %s", rec.Body.String())
	}
}

func TestAdminMutationRequiresCSRF(t *testing.T) {
	env := newTestEnv(t)
	cookies, csrf := env.login()

	rec := env.adminDo(http.MethodPost, "/api/admin/tokens", map[string]string{"name": "mbp"}, cookies, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("create token without csrf = %d, want 403", rec.Code)
	}
	rec = env.adminDo(http.MethodPost, "/api/admin/tokens", map[string]string{"name": "mbp"}, cookies, "wrong-csrf")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("create token with wrong csrf = %d, want 403", rec.Code)
	}
	rec = env.adminDo(http.MethodPost, "/api/admin/tokens", map[string]string{"name": "mbp"}, cookies, csrf)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create token with valid csrf = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAdminLogoutClearsSession(t *testing.T) {
	env := newTestEnv(t)
	cookies, csrf := env.login()
	rec := env.adminDo(http.MethodPost, "/api/admin/logout", nil, cookies, csrf)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want 204", rec.Code)
	}
	rec = env.adminDo(http.MethodGet, "/api/admin/session", nil, cookies, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("session after logout status = %d, want 401", rec.Code)
	}
}

func TestAdminSessionExpires(t *testing.T) {
	env := newTestEnv(t)
	cookies, _ := env.login()
	env.clock = env.clock.Add(13 * time.Hour)
	rec := env.adminDo(http.MethodGet, "/api/admin/session", nil, cookies, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expired session status = %d, want 401 body=%s", rec.Code, rec.Body.String())
	}
}

func TestAdminLoginWithMalformedBody(t *testing.T) {
	env := newTestEnv(t)
	rec := env.do(http.MethodPost, "/api/admin/login", "{", nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed login body = %d, want 400", rec.Code)
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("error response not json: %v", err)
	}
}
