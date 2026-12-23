package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"zet/internal/jobs"
	"zet/internal/store"
)

func (s *Server) jobRoutes() {
	s.mux.HandleFunc("GET /api/v1/tasks", s.listTasks)
	s.mux.HandleFunc("POST /api/v1/tasks", s.createTask)
	s.route("/api/v1/tasks/{id}", http.MethodGet, s.taskDetail)
	s.route("/api/v1/runs/{id}", http.MethodGet, s.runDetail)
	s.route("/api/v1/runs/{id}/cancel", http.MethodPost, s.cancelRun)
	s.route("/api/v1/runs/{id}/tests", http.MethodPost, s.createTest)
	s.route("/api/v1/runs/{id}/events", http.MethodGet, s.runEvents)
	s.route("/api/v1/runs/{id}/stream", http.MethodGet, s.runStream)
}
func (s *Server) jobError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, jobs.ErrInvalid):
		problem(w, 400, "invalid_task", "Invalid task, prompt or agent profile")
	case errors.Is(err, jobs.ErrLocalConsent):
		problem(w, 403, "local_consent_required", "Trusted local execution requires explicit consent")
	case errors.Is(err, store.ErrState):
		problem(w, 409, "invalid_run_state", "Run is not eligible for this operation")
	case errors.Is(err, store.ErrJobLimit):
		problem(w, 429, "job_limit", "Task, run or active queue limit reached")
	case errors.Is(err, store.ErrNotFound):
		problem(w, 404, "not_found", "Task or run not found")
	default:
		s.internal(w, r, err)
	}
}
func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	if !s.canWrite(w, r) {
		return
	}
	session, ok := s.currentSession(w, r)
	if !ok {
		return
	}
	var req *jobs.TaskRequest
	if !readJSONLimit(w, r, &req, 128<<10) {
		return
	}
	if req == nil {
		problem(w, 400, "invalid_task", "Expected a task object")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	result, err := s.jobs.CreateTask(ctx, session.UserID, *req)
	if err != nil {
		if errors.Is(err, jobs.ErrInvalid) || errors.Is(err, jobs.ErrLocalConsent) || errors.Is(err, store.ErrJobLimit) {
			s.jobError(w, r, err)
		} else {
			s.workspaceError(w, r, err)
		}
		return
	}
	data(w, 201, result)
}
func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	if !s.canRead(w, r) {
		return
	}
	limit, ok := queryInt(r, "limit", 50, 1, 100)
	offset, ok2 := queryInt(r, "offset", 0, 0, 128)
	if !ok || !ok2 {
		problem(w, 400, "invalid_pagination", "Invalid task pagination")
		return
	}
	out, err := s.store.ListTasks(r.Context(), int(limit), int(offset))
	if err != nil {
		s.jobError(w, r, err)
		return
	}
	data(w, 200, out)
}
func (s *Server) taskDetail(w http.ResponseWriter, r *http.Request) {
	if !s.canRead(w, r) {
		return
	}
	out, err := s.store.TaskDetail(r.Context(), r.PathValue("id"))
	if err != nil {
		s.jobError(w, r, err)
		return
	}
	data(w, 200, out)
}
func (s *Server) runDetail(w http.ResponseWriter, r *http.Request) {
	if !s.canRead(w, r) {
		return
	}
	out, err := s.store.GetRun(r.Context(), r.PathValue("id"))
	if err != nil {
		s.jobError(w, r, err)
		return
	}
	data(w, 200, out)
}
func (s *Server) cancelRun(w http.ResponseWriter, r *http.Request) {
	if !s.canWrite(w, r) {
		return
	}
	out, err := s.jobs.Cancel(r.Context(), r.PathValue("id"))
	if err != nil {
		s.jobError(w, r, err)
		return
	}
	data(w, 200, out)
}
func (s *Server) createTest(w http.ResponseWriter, r *http.Request) {
	if !s.canWrite(w, r) {
		return
	}
	var req *jobs.TestRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req == nil {
		problem(w, 400, "invalid_task", "Expected a test object")
		return
	}
	out, err := s.jobs.CreateTest(r.Context(), r.PathValue("id"), *req)
	if err != nil {
		s.jobError(w, r, err)
		return
	}
	data(w, 201, out)
}
func queryInt(r *http.Request, key string, def, min, max int64) (int64, bool) {
	values, exists := r.URL.Query()[key]
	if !exists {
		return def, true
	}
	if len(values) != 1 {
		return 0, false
	}
	v, err := strconv.ParseInt(values[0], 10, 64)
	return v, err == nil && v >= min && v <= max
}
func (s *Server) runEvents(w http.ResponseWriter, r *http.Request) {
	if !s.canRead(w, r) {
		return
	}
	id := r.PathValue("id")
	run, err := s.store.GetRun(r.Context(), id)
	if err != nil {
		s.jobError(w, r, err)
		return
	}
	after, ok := queryInt(r, "after", 0, 0, run.LastSeq)
	limit, ok2 := queryInt(r, "limit", 100, 1, 100)
	if !ok || !ok2 {
		problem(w, 400, "invalid_cursor", "Invalid event cursor or page size")
		return
	}
	events, err := s.store.Events(r.Context(), id, after, int(limit))
	if err != nil {
		s.jobError(w, r, err)
		return
	}
	if len(events) > 0 {
		after = events[len(events)-1].Seq
	}
	data(w, 200, map[string]any{"items": events, "next_after": after, "run": run})
}
