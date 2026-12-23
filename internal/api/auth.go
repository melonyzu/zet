package api

import (
	"errors"
	"net/http"
	"time"

	"zet/internal/auth"
	"zet/internal/store"
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type sessionResponse struct {
	User struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	} `json:"user"`
	CSRFToken string    `json:"csrf_token"`
	ExpiresAt time.Time `json:"expires_at"`
}

func responseFor(s store.Session) sessionResponse {
	var out sessionResponse
	out.User.ID = s.UserID
	out.User.Username = s.Username
	out.CSRFToken = s.CSRFToken
	out.ExpiresAt = s.ExpiresAt
	return out
}

func (s *Server) loginCSRF(w http.ResponseWriter, r *http.Request) {
	// Cross-origin navigation must not be able to replace the login nonce.
	// Non-browser clients can omit Sec-Fetch-Site; they must prove the origin
	// and nonce when submitting credentials.
	if v := r.Header.Get("Sec-Fetch-Site"); v != "" && v != "same-origin" && v != "none" {
		problem(w, http.StatusForbidden, "origin_denied", "Request origin is not allowed")
		return
	}
	if v := r.Header.Get("Origin"); v != "" && v != s.cfg.PublicOrigin {
		problem(w, http.StatusForbidden, "origin_denied", "Request origin is not allowed")
		return
	}
	token, err := auth.NewCSRFToken()
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.cookie(w, "login_csrf", token, 10*time.Minute)
	data(w, http.StatusOK, map[string]string{"csrf_token": token})
}

func (s *Server) loginHandler(w http.ResponseWriter, r *http.Request) {
	if !s.requireOrigin(w, r) {
		return
	}
	if !auth.ValidCSRF(s.readCookie(r, "login_csrf"), r.Header.Get("X-CSRF-Token")) {
		problem(w, http.StatusForbidden, "csrf_invalid", "Login CSRF token is missing or invalid")
		return
	}
	if !s.login.allow(r, time.Now()) {
		w.Header().Set("Retry-After", "60")
		problem(w, http.StatusTooManyRequests, "rate_limited", "Too many login attempts; try again later")
		return
	}
	var req *loginRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req == nil || req.Username == "" || req.Password == "" {
		problem(w, http.StatusBadRequest, "invalid_credentials_input", "Username and password are required")
		return
	}
	token, session, err := s.auth.Login(r.Context(), req.Username, req.Password, s.readCookie(r, "session"))
	switch {
	case errors.Is(err, auth.ErrCredentials):
		problem(w, http.StatusUnauthorized, "invalid_credentials", "Invalid username or password")
		return
	case errors.Is(err, auth.ErrBusy):
		w.Header().Set("Retry-After", "1")
		problem(w, http.StatusTooManyRequests, "authentication_busy", "Try again shortly")
		return
	case err != nil:
		s.internal(w, r, err)
		return
	}
	s.cookie(w, "session", token, time.Until(session.ExpiresAt))
	s.cookie(w, "login_csrf", "", -time.Second)
	data(w, http.StatusOK, responseFor(session))
}

func (s *Server) currentSession(w http.ResponseWriter, r *http.Request) (store.Session, bool) {
	session, err := s.auth.Session(r.Context(), s.readCookie(r, "session"))
	if errors.Is(err, auth.ErrSession) {
		problem(w, http.StatusUnauthorized, "unauthenticated", "Sign in required")
		return store.Session{}, false
	}
	if err != nil {
		s.internal(w, r, err)
		return store.Session{}, false
	}
	return session, true
}

func (s *Server) sessionHandler(w http.ResponseWriter, r *http.Request) {
	session, ok := s.currentSession(w, r)
	if !ok {
		return
	}
	data(w, http.StatusOK, responseFor(session))
}

func (s *Server) logoutHandler(w http.ResponseWriter, r *http.Request) {
	if !s.requireOrigin(w, r) {
		return
	}
	session, ok := s.currentSession(w, r)
	if !ok {
		return
	}
	if !auth.ValidCSRF(session.CSRFToken, r.Header.Get("X-CSRF-Token")) {
		problem(w, http.StatusForbidden, "csrf_invalid", "Session CSRF token is missing or invalid")
		return
	}
	if err := s.auth.Logout(r.Context(), s.readCookie(r, "session")); err != nil {
		s.internal(w, r, err)
		return
	}
	s.cookie(w, "session", "", -time.Second)
	data(w, http.StatusOK, map[string]bool{"logged_out": true})
}
