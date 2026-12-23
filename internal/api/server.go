// Package api serves the same-origin HTTP interface.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"zet/internal/auth"
	"zet/internal/config"
	"zet/internal/jobs"
	"zet/internal/store"
	"zet/internal/workspace"
)

type Server struct {
	cfg         config.Config
	store       *store.Store
	auth        *auth.Service
	log         *slog.Logger
	login       loginLimiter
	workspaces  *workspace.Manager
	mux         *http.ServeMux
	jobs        *jobs.Service
	streamCtx   context.Context
	streamStop  context.CancelFunc
	streamSlots chan struct{}
}

func New(cfg config.Config, db *store.Store, logger *slog.Logger) (*Server, error) {
	s := &Server{
		cfg: cfg, store: db, auth: auth.New(db, cfg.TTL()),
		log: logger, mux: http.NewServeMux(),
		workspaces: workspace.New(cfg, db),
	}
	var err error
	s.jobs, err = jobs.New(cfg.Agents, db, s.workspaces, logger)
	if err != nil {
		return nil, err
	}
	s.streamCtx, s.streamStop = context.WithCancel(context.Background())
	s.streamSlots = make(chan struct{}, 16)
	s.jobRoutes()
	s.resultRoutes()
	s.route("/healthz", http.MethodGet, s.liveness)
	s.route("/readyz", http.MethodGet, s.readiness)
	s.route("/api/v1/auth/csrf", http.MethodGet, s.loginCSRF)
	s.route("/api/v1/auth/login", http.MethodPost, s.loginHandler)
	s.route("/api/v1/auth/logout", http.MethodPost, s.logoutHandler)
	s.route("/api/v1/auth/session", http.MethodGet, s.sessionHandler)
	s.workspaceRoutes()
	s.route("/api/v1/providers", http.MethodGet, s.providers)
	s.route("/api/v1/agents", http.MethodGet, s.agentProfiles)
	s.mux.HandleFunc("/", s.frontend)
	return s, nil
}

func (s *Server) Start(ctx context.Context) error { return s.jobs.Start(ctx) }
func (s *Server) Close()                          { s.streamStop(); s.jobs.Close() }

func (s *Server) route(path, method string, h http.HandlerFunc) {
	s.mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			w.Header().Set("Allow", method)
			problem(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed")
			return
		}
		h(w, r)
	})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	if s.cfg.SecureCookies() {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) liveness(w http.ResponseWriter, _ *http.Request) {
	data(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) readiness(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		s.log.Warn("database readiness check failed")
		problem(w, http.StatusServiceUnavailable, "database_unavailable", "Database not ready")
		return
	}
	exists, err := s.store.HasUser(r.Context())
	if err != nil {
		s.log.Warn("account readiness check failed")
		problem(w, http.StatusServiceUnavailable, "database_unavailable", "Database not ready")
		return
	}
	if !exists {
		problem(w, http.StatusServiceUnavailable, "setup_required", "Initial local account setup required")
		return
	}
	blocked, err := s.store.HasUnconfirmed(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	data(w, http.StatusOK, map[string]any{"status": "ready", "scope": "backend", "scheduler_blocked": blocked})
}

func (s *Server) requireOrigin(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("Origin") != s.cfg.PublicOrigin || len(r.Header.Values("Origin")) != 1 {
		problem(w, http.StatusForbidden, "origin_denied", "Request origin is not allowed")
		return false
	}
	return true
}

// Record the failure category without risking sensitive database parameters
// or request data in logs.
func (s *Server) internal(w http.ResponseWriter, r *http.Request, err error) {
	s.log.Error("request failed", "method", r.Method, "error_type", errorType(err))
	problem(w, http.StatusInternalServerError, "internal", "Request could not be completed")
}

func errorType(err error) string {
	if errors.Is(err, store.ErrNotFound) {
		return "not_found"
	}
	return "backend_error"
}

func (s *Server) cookieName(kind string) string {
	if s.cfg.SecureCookies() {
		return "__Host-zet_" + kind
	}
	return "zet_" + kind
}

func (s *Server) cookie(w http.ResponseWriter, kind, value string, ttl time.Duration) {
	c := &http.Cookie{
		Name: s.cookieName(kind), Value: value, Path: "/",
		Secure: s.cfg.SecureCookies(), HttpOnly: true, SameSite: http.SameSiteStrictMode,
		MaxAge: int(ttl.Seconds()),
	}
	if ttl < 0 {
		c.MaxAge = -1
		c.Expires = time.Unix(1, 0).UTC()
	} else {
		c.Expires = time.Now().UTC().Add(ttl)
	}
	http.SetCookie(w, c)
}

func (s *Server) readCookie(r *http.Request, kind string) string {
	// Reject ambiguous cookies instead of selecting one.
	cookies := r.CookiesNamed(s.cookieName(kind))
	if len(cookies) != 1 {
		return ""
	}
	return cookies[0].Value
}
