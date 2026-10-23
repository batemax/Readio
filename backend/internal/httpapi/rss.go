package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"readio/backend/internal/auth"
	"readio/backend/internal/storage"
)

func (s *Server) handleRSS(w http.ResponseWriter, r *http.Request) {
	file := r.PathValue("file")
	if !strings.HasSuffix(file, ".xml") {
		s.writeError(w, http.StatusNotFound, "not_found", "Feed not found", nil)
		return
	}
	token := strings.TrimSuffix(file, ".xml")
	if token == "" {
		s.writeError(w, http.StatusNotFound, "not_found", "Feed not found", nil)
		return
	}
	feed, err := s.app.Store.GetFeedByTokenHash(r.Context(), auth.HashToken(token))
	if errors.Is(err, storage.ErrNotFound) {
		s.writeError(w, http.StatusNotFound, "not_found", "Feed not found", nil)
		return
	}
	if err != nil {
		s.logger.Printf("rss: lookup token: %v", err)
		s.writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error", nil)
		return
	}
	snapshot, err := s.app.Store.GetSnapshot(r.Context(), feed.ID)
	if errors.Is(err, storage.ErrNotFound) {
		w.Header().Set("Retry-After", "30")
		s.writeError(w, http.StatusServiceUnavailable, "feed_not_ready", "Feed has not been published yet", nil)
		return
	}
	if err != nil {
		s.logger.Printf("rss: load snapshot: %v", err)
		s.writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error", nil)
		return
	}
	etag := `"` + snapshot.ContentHash + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache")
	if matchesETag(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(snapshot.RSSXML))
}

func matchesETag(header, etag string) bool {
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" || candidate == etag {
			return true
		}
		if strings.HasPrefix(candidate, "W/") && strings.TrimPrefix(candidate, "W/") == etag {
			return true
		}
	}
	return false
}
