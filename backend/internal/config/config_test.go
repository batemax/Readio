package config

import (
	"encoding/base64"
	"strings"
	"testing"
)

func validEnv(t *testing.T) {
	t.Helper()
	t.Setenv("PUBLIC_BASE_URL", "https://readio.example.com")
	t.Setenv("ADMIN_PASSWORD", "correct horse battery")
	t.Setenv("APP_SECRET", base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	t.Setenv("DB_DRIVER", "sqlite")
	t.Setenv("SQLITE_PATH", "/tmp/readio-test.db")
}

func TestLoadValid(t *testing.T) {
	validEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.SecureCookies {
		t.Fatal("https base URL must enable secure cookies")
	}
	if cfg.PublicOrigin != "https://readio.example.com" {
		t.Fatalf("unexpected origin %q", cfg.PublicOrigin)
	}
	if cfg.DefaultFetchIntervalMins != 30 || cfg.DefaultMaxItems != 500 {
		t.Fatalf("unexpected defaults: %d/%d", cfg.DefaultFetchIntervalMins, cfg.DefaultMaxItems)
	}
}

func TestLoadRejectsBadConfig(t *testing.T) {
	cases := map[string]func(t *testing.T){
		"missing public url": func(t *testing.T) { t.Setenv("PUBLIC_BASE_URL", "") },
		"path in public url": func(t *testing.T) { t.Setenv("PUBLIC_BASE_URL", "https://x.example/sub") },
		"short password":     func(t *testing.T) { t.Setenv("ADMIN_PASSWORD", "short") },
		"bad secret":         func(t *testing.T) { t.Setenv("APP_SECRET", "not-base64") },
		"bad driver":         func(t *testing.T) { t.Setenv("DB_DRIVER", "mysql") },
		"postgres no dsn":    func(t *testing.T) { t.Setenv("DB_DRIVER", "postgres"); t.Setenv("DATABASE_URL", "") },
		"bad default items":  func(t *testing.T) { t.Setenv("DEFAULT_MAX_ITEMS", "0") },
		"bad proxy cidr":     func(t *testing.T) { t.Setenv("TRUSTED_PROXY_CIDRS", "not-a-cidr") },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			validEnv(t)
			mutate(t)
			if _, err := Load(); err == nil {
				t.Fatal("expected error")
			} else if strings.Contains(err.Error(), "0123456789abcdef") {
				t.Fatal("error must not contain secrets")
			}
		})
	}
}
