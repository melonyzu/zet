package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"zet/internal/auth"
	"zet/internal/config"
	"zet/internal/store"
)

const (
	origin = "https://zet.example.com"
	pass   = "integration-test-password"
)

func testServer(t *testing.T, setup bool) (*Server, *store.Store) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	cfg := config.Config{Listen: "127.0.0.1:8080", PublicOrigin: origin, DataDir: dir, SessionTTL: "1h"}
	db, err := store.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if setup {
		if err := auth.New(db, cfg.TTL()).Setup(context.Background(), "admin", pass); err != nil {
			t.Fatal(err)
		}
	}
	s, err := New(cfg, db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s, db
}

func request(s *Server, method, path, body, originHeader, csrf string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if originHeader != "" {
		r.Header.Set("Origin", originHeader)
	}
	if csrf != "" {
		r.Header.Set("X-CSRF-Token", csrf)
	}
	for _, cookie := range cookies {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func requireStatus(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status %d, expected %d: %s", w.Code, want, w.Body.String())
	}
}

func cookieNamed(t *testing.T, w *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("missing cookie %s", name)
	return nil
}

func loginNonce(t *testing.T, s *Server) (string, *http.Cookie) {
	t.Helper()
	w := request(s, http.MethodGet, "/api/v1/auth/csrf", "", "", "")
	requireStatus(t, w, 200)
	var payload struct {
		Data struct {
			CSRF string `json:"csrf_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	cookie := cookieNamed(t, w, "__Host-zet_login_csrf")
	if cookie.Value != payload.Data.CSRF || !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode ||
		cookie.Path != "/" || cookie.Domain != "" {
		t.Fatal("invalid login CSRF cookie")
	}
	return payload.Data.CSRF, cookie
}

func doLogin(t *testing.T, s *Server, prior ...*http.Cookie) (*http.Cookie, sessionResponse) {
	t.Helper()
	csrf, nonce := loginNonce(t, s)
	cookies := append([]*http.Cookie{nonce}, prior...)
	w := request(s, http.MethodPost, "/api/v1/auth/login",
		`{"username":"admin","password":"`+pass+`"}`, origin, csrf, cookies...)
	requireStatus(t, w, 200)
	cookie := cookieNamed(t, w, "__Host-zet_session")
	if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode ||
		cookie.Path != "/" || cookie.Domain != "" || cookie.MaxAge <= 0 {
		t.Fatal("invalid session cookie")
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Strict-Transport-Security") == "" {
		t.Fatal("missing security headers")
	}
	if strings.Contains(w.Body.String(), cookie.Value) || strings.Contains(w.Body.String(), pass) {
		t.Fatal("credentials leaked in response")
	}
	var payload struct {
		Data sessionResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Data.User.Username != "admin" || payload.Data.CSRFToken == "" || payload.Data.User.ID == "" {
		t.Fatalf("invalid session response: %+v", payload.Data)
	}
	return cookie, payload.Data
}

func TestAccountAndSessionHTTP(t *testing.T) {
	s, _ := testServer(t, true)
	requireStatus(t, request(s, http.MethodGet, "/api/v1/auth/session", "", "", ""), 401)

	cookie, session := doLogin(t, s)
	requireStatus(t, request(s, http.MethodGet, "/api/v1/auth/session", "", "", "", cookie), 200)
	requireStatus(t, request(s, http.MethodPost, "/api/v1/auth/logout", "", "https://attacker.example", session.CSRFToken, cookie), 403)
	requireStatus(t, request(s, http.MethodPost, "/api/v1/auth/logout", "", origin, "bad", cookie), 403)
	requireStatus(t, request(s, http.MethodGet, "/api/v1/auth/session", "", "", "", cookie), 200)

	next, nextSession := doLogin(t, s, cookie)
	if next.Value == cookie.Value || session.CSRFToken == nextSession.CSRFToken {
		t.Fatal("session/CSRF token not rotated")
	}
	requireStatus(t, request(s, http.MethodGet, "/api/v1/auth/session", "", "", "", cookie), 401)
	requireStatus(t, request(s, http.MethodPost, "/api/v1/auth/logout", "", origin, nextSession.CSRFToken, next), 200)
	requireStatus(t, request(s, http.MethodGet, "/api/v1/auth/session", "", "", "", next), 401)
}

func TestLoginOriginAndCSRF(t *testing.T) {
	s, _ := testServer(t, true)
	csrf, nonce := loginNonce(t, s)
	body := `{"username":"admin","password":"` + pass + `"}`
	requireStatus(t, request(s, http.MethodPost, "/api/v1/auth/login", body, "", csrf, nonce), 403)
	requireStatus(t, request(s, http.MethodPost, "/api/v1/auth/login", body, "https://other.example", csrf, nonce), 403)
	requireStatus(t, request(s, http.MethodPost, "/api/v1/auth/login", body, origin, "", nonce), 403)
	requireStatus(t, request(s, http.MethodPost, "/api/v1/auth/login", body, origin, csrf), 403)
	requireStatus(t, request(s, http.MethodPost, "/api/v1/auth/login", body, origin, csrf, nonce, nonce), 403)
	requireStatus(t, request(s, http.MethodPost, "/api/v1/auth/login", body, origin, "mismatch", nonce), 403)

	r := httptest.NewRequest(http.MethodGet, "/api/v1/auth/csrf", nil)
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	requireStatus(t, w, 403)
}

func TestInputAndRateLimit(t *testing.T) {
	s, _ := testServer(t, true)
	csrf, nonce := loginNonce(t, s)
	path := "/api/v1/auth/login"
	for _, tc := range []struct {
		body string
		code int
	}{
		{`{"username":"admin","password":"x","extra":true}`, 400},
		{`null`, 400},
		{`{"username":"admin","password":"x"} {}`, 400},
		{`{"username":"admin","password":"` + strings.Repeat("x", 5000) + `"}`, 413},
		{`{"username":"admin","password":"wrong"}`, 401},
	} {
		requireStatus(t, request(s, http.MethodPost, path, tc.body, origin, csrf, nonce), tc.code)
	}
	w := request(s, http.MethodPost, path, `{"username":"admin","password":"wrong"}`, origin, csrf, nonce)
	requireStatus(t, w, 429)
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("missing retry header")
	}
}

func TestHealthAndRoutes(t *testing.T) {
	s, _ := testServer(t, false)
	requireStatus(t, request(s, http.MethodGet, "/healthz", "", "", ""), 200)
	requireStatus(t, request(s, http.MethodGet, "/readyz", "", "", ""), 503)
	requireStatus(t, request(s, http.MethodGet, "/not-a-route", "", "", ""), 404)
	requireStatus(t, request(s, http.MethodGet, "/api/v1/auth/login", "", "", ""), 405)
	requireStatus(t, request(s, http.MethodPost, "/api/v1/auth/setup", "{}", origin, ""), 404)
}

func TestLoginLimiterIgnoresSpoofedForwarding(t *testing.T) {
	var limiter loginLimiter
	now := time.Now()
	for i := 0; i < 5; i++ {
		r := httptest.NewRequest("POST", "/api/v1/auth/login", nil)
		r.Header.Set("X-Forwarded-For", "1.2.3.4")
		if !limiter.allow(r, now) {
			t.Fatal("early limit")
		}
	}
	r := httptest.NewRequest("POST", "/api/v1/auth/login", nil)
	r.Header.Set("X-Forwarded-For", "8.8.8.8")
	if limiter.allow(r, now) {
		t.Fatal("spoofed peer bypassed login limit")
	}
	if !limiter.allow(r, now.Add(time.Minute)) {
		t.Fatal("rate limit did not reset")
	}
}
