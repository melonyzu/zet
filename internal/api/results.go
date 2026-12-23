package api

import (
	"errors"
	"net/http"
	"os"
	"time"

	"zet/internal/git"
	"zet/internal/store"
)

func (s *Server) resultRoutes() {
	s.route("/api/v1/runs/{id}/result", http.MethodGet, s.result)
	s.route("/api/v1/runs/{id}/capture", http.MethodPost, s.capture)
	s.route("/api/v1/runs/{id}/commits", http.MethodGet, s.resultCommits)
	s.route("/api/v1/runs/{id}/merge-preview", http.MethodPost, s.mergePreview)
	s.route("/api/v1/runs/{id}/approve", http.MethodPost, s.approve)
	s.route("/api/v1/runs/{id}/export", http.MethodGet, s.exportResult)
}
func (s *Server) resultError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrState):
		problem(w, 409, "invalid_run_state", "Only stopped agent results can be captured")
	case errors.Is(err, git.ErrStale):
		problem(w, 409, "stale_preview", "Result already approved or target changed; refresh preview")
	case errors.Is(err, git.ErrConflict):
		problem(w, 409, "merge_conflict", "Merge has conflicts")
	default:
		s.workspaceError(w, r, err)
	}
}
func (s *Server) result(w http.ResponseWriter, r *http.Request) {
	if !s.canRead(w, r) {
		return
	}
	out, err := s.workspaces.Result(r.Context(), r.PathValue("id"))
	if err != nil {
		s.resultError(w, r, err)
		return
	}
	data(w, 200, out)
}
func (s *Server) capture(w http.ResponseWriter, r *http.Request) {
	if !s.canWrite(w, r) {
		return
	}
	ctx, cancel := opContext(r)
	defer cancel()
	out, err := s.workspaces.Capture(ctx, r.PathValue("id"))
	if err != nil {
		s.resultError(w, r, err)
		return
	}
	data(w, 200, out)
}
func (s *Server) resultCommits(w http.ResponseWriter, r *http.Request) {
	if !s.canRead(w, r) {
		return
	}
	ctx, cancel := opContext(r)
	defer cancel()
	out, err := s.workspaces.ResultCommits(ctx, r.PathValue("id"))
	if err != nil {
		s.resultError(w, r, err)
		return
	}
	data(w, 200, out)
}
func (s *Server) mergePreview(w http.ResponseWriter, r *http.Request) {
	if !s.canWrite(w, r) {
		return
	}
	ctx, cancel := opContext(r)
	defer cancel()
	out, err := s.workspaces.MergePreview(ctx, r.PathValue("id"))
	if err != nil {
		s.resultError(w, r, err)
		return
	}
	data(w, 200, out)
}
func (s *Server) approve(w http.ResponseWriter, r *http.Request) {
	if !s.canWrite(w, r) {
		return
	}
	var req struct {
		Confirm   bool   `json:"confirm"`
		Candidate string `json:"candidate"`
		Target    string `json:"target"`
		Tree      string `json:"tree"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !req.Confirm {
		problem(w, 400, "confirmation_required", "Explicit merge confirmation is required")
		return
	}
	ctx, cancel := opContext(r)
	defer cancel()
	out, err := s.workspaces.Approve(ctx, r.PathValue("id"), req.Candidate, req.Target, req.Tree)
	if err != nil {
		s.resultError(w, r, err)
		return
	}
	data(w, 200, map[string]string{"commit": out})
}
func (s *Server) exportResult(w http.ResponseWriter, r *http.Request) {
	if !s.canRead(w, r) {
		return
	}
	// A download is read-only and never creates a capture or modifies files.
	ctx, cancel := opContext(r)
	defer cancel()
	f, err := s.workspaces.Export(ctx, r.PathValue("id"))
	if err != nil {
		s.resultError(w, r, err)
		return
	}
	defer f.Close()
	defer os.Remove(f.Name())
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment; filename=\"zet-"+r.PathValue("id")+".zip\"")
	http.ServeContent(w, r, "result.zip", time.Time{}, f)
}
