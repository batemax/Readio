// Package httpapi exposes the JSON management API, RSS endpoint and SPA files.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"readio/backend/internal/app"
	"readio/backend/internal/auth"
	"readio/backend/internal/config"
	"readio/backend/internal/storage"
)

const sessionCookieName = "readio_session"

type Server struct {
	app    *app.App
	auth   *auth.Manager
	cfg    config.Config
	logger *log.Logger
}

func NewServer(application *app.App, manager *auth.Manager, cfg config.Config, logger *log.Logger) *Server {
	if logger == nil {
		logger = log.Default()
	}
	return &Server{app: application, auth: manager, cfg: cfg, logger: logger}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/ready", s.handleReady)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", s.requireAuth(s.handleLogout))
	mux.HandleFunc("GET /api/auth/session", s.requireAuth(s.handleSession))

	mux.HandleFunc("GET /api/feeds", s.requireAuth(s.handleListFeeds))
	mux.HandleFunc("POST /api/feeds", s.requireAuth(s.handleCreateFeed))
	mux.HandleFunc("GET /api/feeds/{id}", s.requireAuth(s.handleGetFeed))
	mux.HandleFunc("PUT /api/feeds/{id}", s.requireAuth(s.handleUpdateFeed))
	mux.HandleFunc("DELETE /api/feeds/{id}", s.requireAuth(s.handleDeleteFeed))
	mux.HandleFunc("POST /api/feeds/{id}/refresh", s.requireAuth(s.handleRefreshFeed))
	mux.HandleFunc("GET /api/feeds/{id}/items", s.requireAuth(s.handleFeedItems))
	mux.HandleFunc("POST /api/feeds/{id}/token/reset", s.requireAuth(s.handleResetToken))
	mux.HandleFunc("GET /api/jobs/{id}", s.requireAuth(s.handleGetJob))

	mux.HandleFunc("GET /rss/{file}", s.handleRSS)
	mux.HandleFunc("/", s.handleStatic)

	return s.recoverer(s.securityHeaders(s.csrf(mux)))
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				s.logger.Printf("panic serving request: %v", recovered)
				s.writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error", nil)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; base-uri 'self'; frame-ancestors 'none'; object-src 'none'; form-action 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' http: https:; media-src http: https:; connect-src 'self'")
		next.ServeHTTP(w, r)
	})
}

// csrf enforces a same-origin Origin header on state-changing requests. The
// browser always sends Origin for these cross-origin-capable methods.
func (s *Server) csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			if !s.cfg.DisableOriginCheckForTest {
				origin := r.Header.Get("Origin")
				if origin == "" || normalizeOrigin(origin) != s.cfg.PublicOrigin {
					s.writeError(w, http.StatusForbidden, "origin_forbidden", "Cross-site request rejected", nil)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func normalizeOrigin(origin string) string {
	return strings.TrimSuffix(strings.TrimSpace(origin), "/")
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookieName)
		if err != nil || cookie.Value == "" {
			s.writeError(w, http.StatusUnauthorized, "unauthorized", "Authentication required", nil)
			return
		}
		valid, err := s.auth.SessionValid(r.Context(), cookie.Value, time.Now())
		if err != nil {
			s.logger.Printf("session lookup failed: %v", err)
			s.writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error", nil)
			return
		}
		if !valid {
			s.clearSessionCookie(w)
			s.writeError(w, http.StatusUnauthorized, "unauthorized", "Authentication required", nil)
			return
		}
		next(w, r)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if !s.app.Ready() || s.app.Store.Ping(ctx) != nil {
		s.writeError(w, http.StatusServiceUnavailable, "not_ready", "Service not ready", nil)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookieName, Value: token, Path: "/", HttpOnly: true,
		Secure: s.cfg.SecureCookies, SameSite: http.SameSiteLaxMode,
		Expires: expires, MaxAge: int(time.Until(expires).Seconds()),
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookieName, Value: "", Path: "/", HttpOnly: true,
		Secure: s.cfg.SecureCookies, SameSite: http.SameSiteLaxMode, MaxAge: -1, Expires: time.Unix(1, 0),
	})
}

func (s *Server) writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if status == http.StatusNoContent {
		return
	}
	if err := json.NewEncoder(w).Encode(value); err != nil {
		s.logger.Printf("encode response: %v", err)
	}
}

type errorEnvelope struct {
	Error apiError `json:"error"`
}

type apiError struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

func (s *Server) writeError(w http.ResponseWriter, status int, code, message string, fields map[string]string) {
	s.writeJSON(w, status, errorEnvelope{Error: apiError{Code: code, Message: message, Fields: fields}})
}

const maxJSONBody = 1 << 20

func (s *Server) decodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	if !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		s.writeError(w, http.StatusBadRequest, "invalid_request", "JSON content type required", nil)
		return false
	}
	defer r.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxJSONBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid_request", "Malformed JSON body", nil)
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		s.writeError(w, http.StatusBadRequest, "invalid_request", "Unexpected trailing JSON", nil)
		return false
	}
	return true
}

func (s *Server) mapStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storage.ErrNotFound):
		s.writeError(w, http.StatusNotFound, "not_found", "Resource not found", nil)
	case errors.Is(err, storage.ErrStaleVersion):
		s.writeError(w, http.StatusConflict, "config_version_conflict", "Configuration has changed", nil)
	case errors.Is(err, storage.ErrSnapshotChanged):
		s.writeError(w, http.StatusConflict, "snapshot_changed", "Published snapshot changed", nil)
	case errors.Is(err, storage.ErrConflict):
		s.writeError(w, http.StatusUnprocessableEntity, "validation_error", "Invalid input", map[string]string{"sources": "invalid_source"})
	default:
		var validation *app.ValidationError
		if errors.As(err, &validation) {
			s.writeError(w, http.StatusUnprocessableEntity, "validation_error", "Invalid input", validation.Fields)
			return
		}
		s.logger.Printf("api error: %v", err)
		s.writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error", nil)
	}
}

func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	remote := net.ParseIP(host)
	if remote != nil && s.trustedProxy(remote) {
		if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
			first := strings.TrimSpace(strings.Split(forwarded, ",")[0])
			if ip := net.ParseIP(first); ip != nil {
				return ip.String()
			}
		}
		if realIP := strings.TrimSpace(r.Header.Get("X-Real-IP")); realIP != "" {
			if ip := net.ParseIP(realIP); ip != nil {
				return ip.String()
			}
		}
	}
	return host
}

func (s *Server) trustedProxy(ip net.IP) bool {
	for _, network := range s.cfg.TrustedProxyCIDRs {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

func formatTime(ms int64) string {
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

func formatTimePtr(ms int64) *string {
	if ms <= 0 {
		return nil
	}
	formatted := formatTime(ms)
	return &formatted
}
