package httpapi

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	requestPath := r.URL.Path
	if strings.HasPrefix(requestPath, "/api/") || requestPath == "/api" ||
		strings.HasPrefix(requestPath, "/rss/") || requestPath == "/rss" {
		s.writeError(w, http.StatusNotFound, "not_found", "Resource not found", nil)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		s.writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed", nil)
		return
	}
	root, err := filepath.Abs(s.cfg.StaticDir)
	if err != nil {
		s.writeError(w, http.StatusNotFound, "not_found", "Resource not found", nil)
		return
	}
	clean := path.Clean("/" + requestPath)
	candidate := filepath.Join(root, filepath.FromSlash(clean))
	if !strings.HasPrefix(candidate, root+string(os.PathSeparator)) && candidate != root {
		s.writeError(w, http.StatusNotFound, "not_found", "Resource not found", nil)
		return
	}
	if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
		if strings.HasSuffix(candidate, string(os.PathSeparator)+"index.html") {
			w.Header().Set("Cache-Control", "no-cache")
		}
		http.ServeFile(w, r, candidate)
		return
	}
	if path.Ext(clean) != "" {
		s.writeError(w, http.StatusNotFound, "not_found", "Resource not found", nil)
		return
	}
	index := filepath.Join(root, "index.html")
	if info, err := os.Stat(index); err != nil || !info.Mode().IsRegular() {
		s.writeError(w, http.StatusNotFound, "not_found", "Frontend assets are not built", nil)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, index)
}
