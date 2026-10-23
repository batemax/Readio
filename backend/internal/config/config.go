package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultHTTPAddr   = ":8080"
	defaultSQLitePath = "data/readio.db"
	defaultStaticDir  = "web"
)

// Config is the validated runtime configuration. Secrets are kept in memory only.
type Config struct {
	HTTPAddr                 string
	PublicBaseURL            string
	PublicOrigin             string
	SecureCookies            bool
	AdminPassword            string
	AppSecret                []byte
	DBDriver                 string
	SQLitePath               string
	DatabaseURL              string
	DefaultFetchIntervalMins int
	DefaultMaxItems          int
	TrustedProxyCIDRs        []*net.IPNet
	StaticDir                string
	SessionTTL               time.Duration
	FetchTimeout             time.Duration
	MaxRedirects             int
	MaxResponseBytes         int64
	MaxSourceItems           int
	SourceFetchConcurrency   int
	SchedulerInterval        time.Duration
	JobConcurrency           int
	LoginRateLimitPerMinute  int
	SessionCleanupInterval   time.Duration

	// Test-only switches. They are never read from the environment.
	AllowUnsafeLocalFetch     bool
	DisableOriginCheckForTest bool
}

func (c Config) IsPostgres() bool { return c.DBDriver == "postgres" }

// Load reads and validates configuration from the environment. It never logs values.
func Load() (Config, error) {
	cfg := Config{
		HTTPAddr:                getenv("HTTP_ADDR", defaultHTTPAddr),
		PublicBaseURL:           strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL")),
		AdminPassword:           os.Getenv("ADMIN_PASSWORD"),
		DBDriver:                strings.ToLower(getenv("DB_DRIVER", "sqlite")),
		SQLitePath:              getenv("SQLITE_PATH", defaultSQLitePath),
		DatabaseURL:             strings.TrimSpace(os.Getenv("DATABASE_URL")),
		DefaultMaxItems:         500,
		StaticDir:               getenv("STATIC_DIR", defaultStaticDir),
		SessionTTL:              24 * time.Hour,
		FetchTimeout:            20 * time.Second,
		MaxRedirects:            5,
		MaxResponseBytes:        10 << 20,
		MaxSourceItems:          10000,
		SourceFetchConcurrency:  4,
		SchedulerInterval:       15 * time.Second,
		JobConcurrency:          4,
		LoginRateLimitPerMinute: 5,
		SessionCleanupInterval:  time.Hour,
	}

	var err error
	if cfg.DefaultFetchIntervalMins, err = intEnv("DEFAULT_FETCH_INTERVAL_MINUTES", 30, 5, 10080); err != nil {
		return Config{}, err
	}
	if cfg.DefaultMaxItems, err = intEnv("DEFAULT_MAX_ITEMS", 500, 1, 5000); err != nil {
		return Config{}, err
	}

	if cfg.PublicBaseURL == "" {
		return Config{}, errors.New("PUBLIC_BASE_URL is required")
	}
	base, err := url.Parse(cfg.PublicBaseURL)
	if err != nil {
		return Config{}, errors.New("PUBLIC_BASE_URL is not a valid URL")
	}
	base.Path = strings.TrimSuffix(base.Path, "/")
	if base.Scheme != "http" && base.Scheme != "https" {
		return Config{}, errors.New("PUBLIC_BASE_URL must use http or https")
	}
	if base.Host == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return Config{}, errors.New("PUBLIC_BASE_URL must be an absolute origin without credentials, query or fragment")
	}
	if base.Path != "" {
		return Config{}, errors.New("PUBLIC_BASE_URL must not contain a path")
	}
	cfg.PublicBaseURL = base.Scheme + "://" + base.Host
	cfg.PublicOrigin = cfg.PublicBaseURL
	cfg.SecureCookies = base.Scheme == "https"

	if len(cfg.AdminPassword) < 12 {
		return Config{}, errors.New("ADMIN_PASSWORD must be at least 12 characters")
	}

	secret, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("APP_SECRET")))
	if err != nil || len(secret) != 32 {
		return Config{}, errors.New("APP_SECRET must be a base64 encoded 32-byte value")
	}
	cfg.AppSecret = secret

	switch cfg.DBDriver {
	case "sqlite":
		if cfg.SQLitePath == "" {
			return Config{}, errors.New("SQLITE_PATH is required for sqlite")
		}
	case "postgres":
		if cfg.DatabaseURL == "" {
			return Config{}, errors.New("DATABASE_URL is required for postgres")
		}
	default:
		return Config{}, fmt.Errorf("unsupported DB_DRIVER %q", cfg.DBDriver)
	}

	cfg.TrustedProxyCIDRs, err = parseCIDRs(os.Getenv("TRUSTED_PROXY_CIDRS"))
	if err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func getenv(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func intEnv(key string, fallback, min, max int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < min || value > max {
		return 0, fmt.Errorf("%s must be an integer between %d and %d", key, min, max)
	}
	return value, nil
}

func parseCIDRs(raw string) ([]*net.IPNet, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var result []*net.IPNet
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		_, network, err := net.ParseCIDR(part)
		if err != nil {
			return nil, fmt.Errorf("TRUSTED_PROXY_CIDRS contains an invalid CIDR")
		}
		result = append(result, network)
	}
	return result, nil
}
