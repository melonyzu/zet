package api

import (
	"net/http"

	"zet/internal/agent"
)

func (s *Server) providers(w http.ResponseWriter, r *http.Request) {
	if !s.canRead(w, r) {
		return
	}
	data(w, 200, agent.Catalog())
}

func (s *Server) agentProfiles(w http.ResponseWriter, r *http.Request) {
	if !s.canRead(w, r) {
		return
	}
	type profile struct {
		TestOnly  bool   `json:"test_only"`
		ID        string `json:"id"`
		Name      string `json:"name"`
		Provider  string `json:"provider"`
		Model     string `json:"model,omitempty"`
		Execution string `json:"execution"`
		Timeout   string `json:"timeout"`
	}
	out := []profile{}
	for _, p := range s.cfg.Agents.Profiles {
		out = append(out, profile{p.TestOnly, p.ID, p.Name, p.Provider, p.Model, p.Mode(), p.Duration().String()})
	}
	data(w, 200, out)
}
