package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strconv"
	"time"

	"zet/internal/auth"
	"zet/internal/git"
	"zet/internal/store"
	"zet/internal/workspace"
)

func (s *Server) workspaceRoutes() {
	s.route("/api/v1/source-options", http.MethodGet, s.sourceOptions)
	s.mux.HandleFunc("/api/v1/sources", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			s.sources(w, r)
		case http.MethodPost:
			s.createSource(w, r)
		default:
			w.Header().Set("Allow", "GET, POST")
			problem(w, 405, "method_not_allowed", "Method not allowed")
		}
	})
	s.route("/api/v1/sources/{id}/branches", http.MethodGet, s.branches)
	s.route("/api/v1/sources/{id}/commits", http.MethodGet, s.commits)
	s.route("/api/v1/sources/{id}/fetch", http.MethodPost, s.fetchSource)
	s.mux.HandleFunc("/api/v1/sources/{id}/workspaces", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			s.listWorkspaces(w, r)
		case http.MethodPost:
			s.prepareWorkspace(w, r)
		default:
			w.Header().Set("Allow", "GET, POST")
			problem(w, 405, "method_not_allowed", "Method not allowed")
		}
	})
	s.route("/api/v1/workspaces/{id}", http.MethodGet, s.getWorkspace)
	s.route("/api/v1/workspaces/{id}/changes", http.MethodGet, s.workspaceChanges)
	s.route("/api/v1/workspaces/{id}/files", http.MethodGet, s.workspaceFiles)
	s.route("/api/v1/workspaces/{id}/file", http.MethodGet, s.workspaceFile)
	s.route("/api/v1/workspaces/{id}/diff", http.MethodGet, s.workspaceDiff)
	s.route("/api/v1/workspaces/{id}/cleanup", http.MethodPost, s.cleanupWorkspace)
}

func (s *Server) canRead(w http.ResponseWriter, r *http.Request) bool {
	_, ok := s.currentSession(w, r)
	return ok
}
func (s *Server) canWrite(w http.ResponseWriter, r *http.Request) bool {
	if !s.requireOrigin(w, r) {
		return false
	}
	session, ok := s.currentSession(w, r)
	if !ok {
		return false
	}
	if len(r.Header.Values("X-CSRF-Token")) != 1 || !auth.ValidCSRF(session.CSRFToken, r.Header.Get("X-CSRF-Token")) {
		problem(w, 403, "csrf_invalid", "Session CSRF token is missing or invalid")
		return false
	}
	return true
}

func (s *Server) workspaceError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, workspace.ErrInvalid), errors.Is(err, git.ErrRef):
		problem(w, 400, "invalid_workspace_request", "Invalid source, branch, commit or workspace request")
	case errors.Is(err, workspace.ErrDenied):
		problem(w, 403, "source_not_authorized", "Source is not authorized by the server configuration")
	case errors.Is(err, store.ErrNotFound), errors.Is(err, os.ErrNotExist):
		problem(w, 404, "not_found", "Source, workspace or file not found")
	case errors.Is(err, workspace.ErrBusy):
		problem(w, 409, "workspace_busy", "Another workspace operation is active; retry shortly")
	case errors.Is(err, workspace.ErrLimit), errors.Is(err, workspace.ErrTreeLimit), errors.Is(err, git.ErrOutput):
		problem(w, 413, "workspace_limit", "Source or workspace size, count or output limit reached")
	case errors.Is(err, workspace.ErrUnsafeTree), errors.Is(err, git.ErrTree):
		problem(w, 422, "unsupported_tree", "Symlinks, submodules, unsupported paths and special files are not supported")
	case errors.Is(err, workspace.ErrCleaned):
		problem(w, 409, "workspace_cleaned", "Workspace has been cleaned up")
	case errors.Is(err, workspace.ErrChangedDuringCopy):
		problem(w, 409, "source_changed", "Source changed while being copied; retry when it is stable")
	case errors.Is(err, git.ErrMissing):
		problem(w, 503, "git_unavailable", "Install Git to use Git sources")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		problem(w, 504, "workspace_timeout", "Workspace operation timed out or was cancelled")
	default:
		// Git stderr and filesystem paths may include sensitive data. Avoid
		// sending either to the browser or logging them by default.
		s.log.Warn("workspace operation failed", "method", r.Method, "error_type", errorType(err))
		problem(w, 422, "workspace_operation_failed", "Workspace operation failed; check the source, Git availability and server configuration")
	}
}

func opContext(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 90*time.Second)
}
func (s *Server) sourceOptions(w http.ResponseWriter, r *http.Request) {
	if !s.canRead(w, r) {
		return
	}
	data(w, 200, s.workspaces.Options())
}
func (s *Server) sources(w http.ResponseWriter, r *http.Request) {
	if !s.canRead(w, r) {
		return
	}
	out, err := s.store.ListSources(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	data(w, 200, out)
}
func (s *Server) createSource(w http.ResponseWriter, r *http.Request) {
	if !s.canWrite(w, r) {
		return
	}
	var req *workspace.CreateRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req == nil {
		problem(w, 400, "invalid_source", "Expected a source object")
		return
	}
	ctx, cancel := opContext(r)
	defer cancel()
	source, err := s.workspaces.Create(ctx, *req)
	if err != nil {
		s.workspaceError(w, r, err)
		return
	}
	data(w, 201, source)
}
func (s *Server) branches(w http.ResponseWriter, r *http.Request) {
	if !s.canRead(w, r) {
		return
	}
	ctx, cancel := opContext(r)
	defer cancel()
	out, err := s.workspaces.Branches(ctx, r.PathValue("id"))
	if err != nil {
		s.workspaceError(w, r, err)
		return
	}
	data(w, 200, out)
}
func (s *Server) commits(w http.ResponseWriter, r *http.Request) {
	if !s.canRead(w, r) {
		return
	}
	ctx, cancel := opContext(r)
	defer cancel()
	out, err := s.workspaces.Commits(ctx, r.PathValue("id"), r.URL.Query().Get("branch"))
	if err != nil {
		s.workspaceError(w, r, err)
		return
	}
	data(w, 200, out)
}
func (s *Server) fetchSource(w http.ResponseWriter, r *http.Request) {
	if !s.canWrite(w, r) {
		return
	}
	ctx, cancel := opContext(r)
	defer cancel()
	if err := s.workspaces.Fetch(ctx, r.PathValue("id")); err != nil {
		s.workspaceError(w, r, err)
		return
	}
	data(w, 200, map[string]bool{"fetched": true})
}
func (s *Server) listWorkspaces(w http.ResponseWriter, r *http.Request) {
	if !s.canRead(w, r) {
		return
	}
	id := r.PathValue("id")
	if _, err := s.workspaces.Source(r.Context(), id); err != nil {
		s.workspaceError(w, r, err)
		return
	}
	out, err := s.store.ListWorkspaces(r.Context(), id)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	data(w, 200, out)
}
func (s *Server) prepareWorkspace(w http.ResponseWriter, r *http.Request) {
	if !s.canWrite(w, r) {
		return
	}
	var req *workspace.PrepareRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req == nil {
		problem(w, 400, "invalid_workspace", "Expected a workspace object")
		return
	}
	ctx, cancel := opContext(r)
	defer cancel()
	out, err := s.workspaces.Prepare(ctx, r.PathValue("id"), *req)
	if err != nil {
		s.workspaceError(w, r, err)
		return
	}
	data(w, 201, out)
}
func (s *Server) getWorkspace(w http.ResponseWriter, r *http.Request) {
	if !s.canRead(w, r) {
		return
	}
	out, err := s.workspaces.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.workspaceError(w, r, err)
		return
	}
	data(w, 200, out)
}
func (s *Server) workspaceChanges(w http.ResponseWriter, r *http.Request) {
	if !s.canRead(w, r) {
		return
	}
	ctx, cancel := opContext(r)
	defer cancel()
	out, err := s.workspaces.Changes(ctx, r.PathValue("id"))
	if err != nil {
		s.workspaceError(w, r, err)
		return
	}
	data(w, 200, out)
}
func (s *Server) workspaceDiff(w http.ResponseWriter, r *http.Request) {
	if !s.canRead(w, r) {
		return
	}
	ctx, cancel := opContext(r)
	defer cancel()
	out, err := s.workspaces.Diff(ctx, r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		s.workspaceError(w, r, err)
		return
	}
	data(w, 200, out)
}
func (s *Server) cleanupWorkspace(w http.ResponseWriter, r *http.Request) {
	if !s.canWrite(w, r) {
		return
	}
	var req struct {
		Confirm bool `json:"confirm"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !req.Confirm {
		problem(w, 400, "confirmation_required", "Explicit cleanup confirmation is required")
		return
	}
	ctx, cancel := opContext(r)
	defer cancel()
	if err := s.workspaces.Cleanup(ctx, r.PathValue("id")); err != nil {
		s.workspaceError(w, r, err)
		return
	}
	data(w, 200, map[string]bool{"cleaned": true})
}

func (s *Server) workspaceFiles(w http.ResponseWriter, r *http.Request) {
	if !s.canRead(w, r) {
		return
	}
	offset := 0
	if raw := r.URL.Query().Get("offset"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 || v > 10000 {
			problem(w, 400, "invalid_offset", "Offset must be between 0 and 10000")
			return
		}
		offset = v
	}
	ctx, cancel := opContext(r)
	defer cancel()
	files, err := s.workspaces.Files(ctx, r.PathValue("id"))
	if err != nil {
		s.workspaceError(w, r, err)
		return
	}
	if offset > len(files) {
		offset = len(files)
	}
	end := min(offset+200, len(files))
	data(w, 200, map[string]any{"items": files[offset:end], "total": len(files), "next_offset": end})
}
func (s *Server) workspaceFile(w http.ResponseWriter, r *http.Request) {
	if !s.canRead(w, r) {
		return
	}
	ctx, cancel := opContext(r)
	defer cancel()
	out, err := s.workspaces.Preview(ctx, r.PathValue("id"), r.URL.Query().Get("path"))
	if err != nil {
		s.workspaceError(w, r, err)
		return
	}
	data(w, 200, out)
}
