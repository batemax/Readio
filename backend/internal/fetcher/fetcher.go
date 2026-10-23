// Package fetcher performs bounded HTTP fetches with SSRF-safe dialing.
package fetcher

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"readio/backend/internal/feed"
)

const (
	ErrCodeUnreachable  = "source_unreachable"
	ErrCodeTimeout      = "source_timeout"
	ErrCodeForbidden    = "source_forbidden"
	ErrCodeTooLarge     = "source_too_large"
	ErrCodeUnsupported  = "source_unsupported_format"
	ErrCodeInvalidXML   = "source_invalid_xml"
	userAgent           = "Readio/0.1"
	maxSourceBodyBytes  = int64(10 << 20)
	defaultFetchTimeout = 20 * time.Second
	defaultMaxRedirects = 5
)

// Result is a successful HTTP response limited to the configured body size.
type Result struct {
	Status       int
	Body         []byte
	ETag         string
	LastModified string
	ContentType  string
	NotModified  bool
}

// Error carries a stable, non-secret error code for storage and the UI.
type Error struct {
	Code       string
	HTTPStatus int
	Err        error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return e.Code + ": " + e.Err.Error()
	}
	return e.Code
}

func (e *Error) Unwrap() error { return e.Err }

// Fetcher is safe for concurrent use.
type Fetcher struct {
	client           *http.Client
	timeout          time.Duration
	maxBytes         int64
	maxRedirects     int
	allowUnsafeLocal bool
}

// New builds a fetcher. allowUnsafeLocal is reserved for tests and must never
// be enabled from production configuration.
func New(timeout time.Duration, maxBytes int64, maxRedirects int, allowUnsafeLocal bool) *Fetcher {
	if timeout <= 0 {
		timeout = defaultFetchTimeout
	}
	if maxBytes <= 0 {
		maxBytes = maxSourceBodyBytes
	}
	if maxRedirects <= 0 {
		maxRedirects = defaultMaxRedirects
	}
	f := &Fetcher{timeout: timeout, maxBytes: maxBytes, maxRedirects: maxRedirects, allowUnsafeLocal: allowUnsafeLocal}
	transport := &http.Transport{
		Proxy:                 nil, // never honor environment proxies
		DialContext:           f.dialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
		ExpectContinueTimeout: 2 * time.Second,
	}
	f.client = &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= f.maxRedirects {
				return &Error{Code: ErrCodeUnreachable, Err: errors.New("too many redirects")}
			}
			if _, err := f.ValidateURL(req.Context(), req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}
	return f
}

// ValidateURL checks URL syntax and resolves every address to reject private,
// loopback, link-local, reserved and metadata targets.
func (f *Fetcher) ValidateURL(ctx context.Context, raw string) (string, error) {
	normalized, err := feed.NormalizeURL(raw, "")
	if err != nil {
		return "", &Error{Code: ErrCodeUnreachable, Err: errors.New("invalid source URL")}
	}
	parsed, err := url.Parse(normalized)
	if err != nil {
		return "", &Error{Code: ErrCodeUnreachable}
	}
	if !f.allowUnsafeLocal {
		if err := checkPort(parsed); err != nil {
			return "", err
		}
		host := parsed.Hostname()
		lower := strings.ToLower(host)
		if lower == "localhost" || strings.HasSuffix(lower, ".localhost") || strings.HasSuffix(lower, ".local") || strings.HasSuffix(lower, ".internal") {
			return "", &Error{Code: ErrCodeUnreachable, Err: errors.New("private host is not allowed")}
		}
		if ip, err := netip.ParseAddr(host); err == nil {
			if !isPublicIP(ip) {
				return "", &Error{Code: ErrCodeUnreachable, Err: errors.New("private address is not allowed")}
			}
		} else {
			addresses, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil || len(addresses) == 0 {
				return "", &Error{Code: ErrCodeUnreachable, Err: errors.New("host cannot be resolved")}
			}
			for _, address := range addresses {
				ip, ok := netip.AddrFromSlice(address.IP)
				if !ok || !isPublicIP(ip) {
					return "", &Error{Code: ErrCodeUnreachable, Err: errors.New("host resolves to a private address")}
				}
			}
		}
	}
	return normalized, nil
}

func checkPort(parsed *url.URL) error {
	port := parsed.Port()
	if port == "" {
		return nil
	}
	if parsed.Scheme == "http" && port == "80" {
		return nil
	}
	if parsed.Scheme == "https" && port == "443" {
		return nil
	}
	return &Error{Code: ErrCodeUnreachable, Err: errors.New("non-standard port is not allowed")}
}

var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("ff00::/8"),
	netip.MustParsePrefix("2001:db8::/32"),
}

func isPublicIP(ip netip.Addr) bool {
	if !ip.IsValid() {
		return false
	}
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	for _, prefix := range blockedPrefixes {
		if prefix.Contains(ip) {
			return false
		}
	}
	return ip.IsGlobalUnicast()
}

func IsPublicIP(ip netip.Addr) bool { return isPublicIP(ip) }

func (f *Fetcher) dialContext(ctx context.Context, network, address string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	if f.allowUnsafeLocal {
		return dialer.DialContext(ctx, network, address)
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if port != "80" && port != "443" {
		return nil, &Error{Code: ErrCodeUnreachable, Err: errors.New("non-standard port is not allowed")}
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !isPublicIP(ip) {
			return nil, &Error{Code: ErrCodeUnreachable, Err: errors.New("private address is not allowed")}
		}
		return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
	}
	addresses, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(addresses) == 0 {
		return nil, &Error{Code: ErrCodeUnreachable, Err: errors.New("host cannot be resolved")}
	}
	var candidate netip.Addr
	for _, address := range addresses {
		ip, ok := netip.AddrFromSlice(address.IP)
		if !ok || !isPublicIP(ip) {
			return nil, &Error{Code: ErrCodeUnreachable, Err: errors.New("host resolves to a private address")}
		}
		if !candidate.IsValid() {
			candidate = ip
		}
	}
	return dialer.DialContext(ctx, network, net.JoinHostPort(candidate.String(), port))
}

// Fetch performs one conditional GET. Errors contain stable codes only.
func (f *Fetcher) Fetch(ctx context.Context, rawURL, etag, lastModified string) (Result, error) {
	normalized, err := f.ValidateURL(ctx, rawURL)
	if err != nil {
		return Result{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, f.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, normalized, nil)
	if err != nil {
		return Result{}, &Error{Code: ErrCodeUnreachable, Err: errors.New("invalid request")}
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml, text/xml;q=0.9, */*;q=0.5")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if lastModified != "" {
		req.Header.Set("If-Modified-Since", lastModified)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return Result{}, classifyError(err)
	}
	defer resp.Body.Close()
	result := Result{
		Status:       resp.StatusCode,
		ETag:         resp.Header.Get("ETag"),
		LastModified: resp.Header.Get("Last-Modified"),
		ContentType:  resp.Header.Get("Content-Type"),
	}
	if resp.StatusCode == http.StatusNotModified {
		result.NotModified = true
		return result, nil
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		return Result{}, &Error{Code: ErrCodeForbidden, HTTPStatus: resp.StatusCode}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return Result{}, &Error{Code: ErrCodeUnreachable, HTTPStatus: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, f.maxBytes+1))
	if err != nil {
		return Result{}, classifyError(err)
	}
	if int64(len(body)) > f.maxBytes {
		return Result{}, &Error{Code: ErrCodeTooLarge}
	}
	result.Body = body
	return result, nil
}

func classifyError(err error) error {
	var fetchErr *Error
	if errors.As(err, &fetchErr) {
		return fetchErr
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: ErrCodeTimeout, Err: errors.New("source timed out")}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &Error{Code: ErrCodeTimeout, Err: errors.New("source timed out")}
	}
	// Do not propagate details that might contain the secret source URL.
	return &Error{Code: ErrCodeUnreachable, Err: errors.New("source request failed")}
}

// ClassifyParseError maps parser failures to stable source error codes.
func ClassifyParseError(err error) string {
	switch {
	case errors.Is(err, feed.ErrUnsupportedFormat):
		return ErrCodeUnsupported
	case errors.Is(err, feed.ErrInvalidXML):
		return ErrCodeInvalidXML
	case errors.Is(err, feed.ErrTooManyItems):
		return ErrCodeUnsupported
	default:
		return ErrCodeInvalidXML
	}
}
