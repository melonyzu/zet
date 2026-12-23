//go:build webui

package api

import (
	"strings"
	"testing"
)

func TestEmbeddedFrontendRoutes(t *testing.T) {
	s, _ := testServer(t, false)
	w := request(s, "GET", "/", "", "", "")
	requireStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), "<title>Zet</title>") {
		t.Fatal("missing entrypoint")
	}
	csp := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe-inline") {
		t.Fatal(csp)
	}
	requireStatus(t, request(s, "GET", "/api/v1/unknown", "", "", ""), 404)
	requireStatus(t, request(s, "GET", "/assets/not-found.js", "", "", ""), 404)
	requireStatus(t, request(s, "POST", "/", "", "", ""), 405)
}
