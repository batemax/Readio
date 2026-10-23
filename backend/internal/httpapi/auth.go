package httpapi

import (
	"net/http"
	"strings"
	"time"
)

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	now := time.Now()
	if !s.auth.Limiter().Allow(ip, now) {
		w.Header().Set("Retry-After", "60")
		s.writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many login attempts", nil)
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if !s.decodeJSON(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Password) == "" || !s.auth.PasswordOK(body.Password) {
		s.writeError(w, http.StatusUnauthorized, "invalid_credentials", "Invalid credentials", nil)
		return
	}
	token, expires, err := s.auth.NewSession(r.Context(), now)
	if err != nil {
		s.logger.Printf("create session: %v", err)
		s.writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error", nil)
		return
	}
	s.setSessionCookie(w, token, expires)
	s.writeJSON(w, http.StatusOK, map[string]bool{"authenticated": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		_ = s.auth.DeleteSession(r.Context(), cookie.Value)
	}
	s.clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	s.writeJSON(w, http.StatusOK, map[string]bool{"authenticated": true})
}
