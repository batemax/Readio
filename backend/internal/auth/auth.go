package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"readio/backend/internal/storage"
)

// Manager validates the single administrator password and manages sessions.
type Manager struct {
	store        *storage.Store
	passwordHash []byte
	sessionTTL   time.Duration
	limiter      *Limiter
}

func NewManager(password string, store *storage.Store, sessionTTL time.Duration) (*Manager, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		return nil, err
	}
	if sessionTTL <= 0 {
		sessionTTL = 24 * time.Hour
	}
	return &Manager{store: store, passwordHash: hash, sessionTTL: sessionTTL, limiter: NewLimiter(5, time.Minute)}, nil
}

func (m *Manager) PasswordOK(password string) bool {
	return bcrypt.CompareHashAndPassword(m.passwordHash, []byte(password)) == nil
}

func (m *Manager) Limiter() *Limiter { return m.limiter }

// NewSession creates a random token and stores only its digest.
func (m *Manager) NewSession(ctx context.Context, now time.Time) (token string, expires time.Time, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, err
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	expires = now.Add(m.sessionTTL)
	if err := m.store.CreateSession(ctx, HashToken(token), now.UnixMilli(), expires.UnixMilli()); err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

func (m *Manager) SessionValid(ctx context.Context, token string, now time.Time) (bool, error) {
	if token == "" {
		return false, nil
	}
	return m.store.SessionValid(ctx, HashToken(token), now.UnixMilli())
}

func (m *Manager) DeleteSession(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return m.store.DeleteSession(ctx, HashToken(token))
}

// Limiter applies a fixed-window per-IP login limit.
type Limiter struct {
	mu       sync.Mutex
	limit    int
	window   time.Duration
	attempts map[string]attempt
}

type attempt struct {
	count int
	start time.Time
}

func NewLimiter(limit int, window time.Duration) *Limiter {
	return &Limiter{limit: limit, window: window, attempts: map[string]attempt{}}
}

func (l *Limiter) Allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	current, ok := l.attempts[key]
	if !ok || now.Sub(current.start) >= l.window {
		l.attempts[key] = attempt{count: 1, start: now}
		return true
	}
	if current.count >= l.limit {
		return false
	}
	current.count++
	l.attempts[key] = current
	return true
}

// Cleanup drops expired windows to keep memory bounded.
func (l *Limiter) Cleanup(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, current := range l.attempts {
		if now.Sub(current.start) >= l.window {
			delete(l.attempts, key)
		}
	}
}
