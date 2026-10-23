package fetcher

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"readio/backend/internal/feed"
)

func TestIsPublicIP(t *testing.T) {
	public := []string{"1.1.1.1", "8.8.8.8", "2001:4860:4860::8888"}
	for _, raw := range public {
		if !IsPublicIP(netip.MustParseAddr(raw)) {
			t.Errorf("%s should be public", raw)
		}
	}
	blocked := []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254",
		"100.64.0.1", "0.0.0.0", "224.0.0.1", "::1", "fc00::1", "fe80::1", "2001:db8::1"}
	for _, raw := range blocked {
		if IsPublicIP(netip.MustParseAddr(raw)) {
			t.Errorf("%s should be blocked", raw)
		}
	}
}

func TestValidateURLRejectsUnsafeTargets(t *testing.T) {
	f := New(time.Second, 1024, 3, false)
	cases := []string{
		"http://127.0.0.1/feed",
		"http://localhost/feed",
		"http://10.0.0.1/feed",
		"http://192.168.1.1/feed",
		"http://169.254.169.254/latest/meta-data",
		"http://example.com:8080/feed",
		"http://user:pass@example.com/feed",
		"file:///etc/passwd",
		"http://[::1]/feed",
		"http://0.0.0.0/feed",
		"http://100.64.0.1/feed",
	}
	for _, raw := range cases {
		if _, err := f.ValidateURL(context.Background(), raw); err == nil {
			t.Errorf("expected rejection for %s", raw)
		}
	}
}

func TestFetchAndConditional(t *testing.T) {
	etag := `"abc"`
	lastModified := "Mon, 02 Jan 2006 15:04:05 GMT"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		w.Header().Set("Last-Modified", lastModified)
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<rss><channel><title>x</title></channel></rss>`))
	}))
	defer server.Close()
	f := New(2*time.Second, 1<<20, 3, true)
	result, err := f.Fetch(context.Background(), server.URL+"/feed.xml", "", "")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if result.Status != 200 || result.ETag != etag || !strings.Contains(string(result.Body), "<rss>") {
		t.Fatalf("unexpected result: %+v", result)
	}
	conditional, err := f.Fetch(context.Background(), server.URL+"/feed.xml", etag, lastModified)
	if err != nil {
		t.Fatalf("conditional Fetch: %v", err)
	}
	if !conditional.NotModified {
		t.Fatal("expected 304")
	}
}

func TestFetchErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/forbidden":
			w.WriteHeader(http.StatusForbidden)
		case "/missing":
			w.WriteHeader(http.StatusNotFound)
		case "/slow":
			time.Sleep(200 * time.Millisecond)
			_, _ = w.Write([]byte("late"))
		case "/large":
			_, _ = w.Write([]byte(strings.Repeat("x", 2048)))
		default:
			_, _ = w.Write([]byte("ok"))
		}
	}))
	defer server.Close()

	f := New(2*time.Second, 1024, 3, true)
	if _, err := f.Fetch(context.Background(), server.URL+"/forbidden", "", ""); errorCode(err) != ErrCodeForbidden {
		t.Fatalf("forbidden code = %q err=%v", errorCode(err), err)
	}
	if _, err := f.Fetch(context.Background(), server.URL+"/missing", "", ""); errorCode(err) != ErrCodeUnreachable {
		t.Fatalf("missing code = %q", errorCode(err))
	}
	if _, err := f.Fetch(context.Background(), server.URL+"/large", "", ""); errorCode(err) != ErrCodeTooLarge {
		t.Fatalf("large code = %q err=%v", errorCode(err), err)
	}
	slow := New(50*time.Millisecond, 1024, 3, true)
	if _, err := slow.Fetch(context.Background(), server.URL+"/slow", "", ""); errorCode(err) != ErrCodeTimeout {
		t.Fatalf("timeout code = %q err=%v", errorCode(err), err)
	}
}

func TestRedirectLimit(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, server.URL+"/next", http.StatusFound)
	}))
	defer server.Close()
	f := New(time.Second, 1024, 2, true)
	_, err := f.Fetch(context.Background(), server.URL, "", "")
	if errorCode(err) != ErrCodeUnreachable {
		t.Fatalf("redirect error = %v", err)
	}
}

func TestClassifyParseError(t *testing.T) {
	if got := ClassifyParseError(feed.ErrUnsupportedFormat); got != ErrCodeUnsupported {
		t.Fatalf("code = %q", got)
	}
	if got := ClassifyParseError(feed.ErrInvalidXML); got != ErrCodeInvalidXML {
		t.Fatalf("code = %q", got)
	}
}

func errorCode(err error) string {
	var fetchErr *Error
	if errors.As(err, &fetchErr) {
		return fetchErr.Code
	}
	return ""
}
