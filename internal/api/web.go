package api

import (
	"io/fs"
	"net/http"
	"strings"

	"zet/web"
)

func (s *Server) frontend(w http.ResponseWriter, r *http.Request) {
	assets := web.Assets()
	// Only the entrypoint and Vite's compiled asset directory are served.
	// Unknown API paths remain JSON errors, never an HTML fallback.
	path := strings.TrimPrefix(r.URL.Path, "/")
	if assets == nil || (path != "" && !strings.HasPrefix(path, "assets/")) {
		problem(w, 404, "not_found", "Route not found")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		problem(w, 405, "method_not_allowed", "Method not allowed")
		return
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self' "+strings.Replace(strings.Replace(s.cfg.PublicOrigin, "https://", "wss://", 1), "http://", "ws://", 1)+"; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	if path == "" {
		index, err := fs.ReadFile(assets, "index.html")
		if err != nil {
			s.internal(w, r, err)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(index)
		return
	}
	if !fs.ValidPath(path) || strings.HasSuffix(path, "/") {
		problem(w, 404, "not_found", "Asset not found")
		return
	}
	info, err := fs.Stat(assets, path)
	if err != nil || !info.Mode().IsRegular() {
		problem(w, 404, "not_found", "Asset not found")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeFileFS(w, r, assets, path)
}
