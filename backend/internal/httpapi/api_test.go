package httpapi_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"readio/backend/internal/app"
	"readio/backend/internal/auth"
	"readio/backend/internal/config"
	"readio/backend/internal/fetcher"
	"readio/backend/internal/httpapi"
	"readio/backend/internal/storage"
)

const testPassword = "correct horse battery"
const testOrigin = "http://readio.test"

type testEnv struct {
	server *httptest.Server
	client *http.Client
	app    *app.App
	store  *storage.Store
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	ctx := context.Background()
	cfg := config.Config{
		HTTPAddr: "127.0.0.1:0", PublicBaseURL: testOrigin, PublicOrigin: testOrigin,
		AdminPassword: testPassword, AppSecret: bytes.Repeat([]byte{7}, 32), DBDriver: "sqlite",
		SQLitePath: filepath.Join(t.TempDir(), "readio.db"), DefaultFetchIntervalMins: 30, DefaultMaxItems: 500,
		SessionTTL: time.Hour, FetchTimeout: 2 * time.Second, MaxRedirects: 5, MaxResponseBytes: 1 << 20,
		MaxSourceItems: 10000, SourceFetchConcurrency: 4, SchedulerInterval: 50 * time.Millisecond,
		JobConcurrency: 2, LoginRateLimitPerMinute: 5, SessionCleanupInterval: time.Hour,
		AllowUnsafeLocalFetch: true,
	}
	driver := "sqlite"
	if dsn := os.Getenv("TEST_POSTGRES_DSN"); dsn != "" {
		driver = "postgres"
		cfg.DBDriver = "postgres"
		cfg.DatabaseURL = dsn
		cfg.SQLitePath = ""
	}
	store, err := storage.Open(ctx, driver, cfg.SQLitePath, cfg.DatabaseURL)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if driver == "postgres" {
		if _, err := store.DB().ExecContext(ctx, `TRUNCATE merge_feeds, sessions CASCADE`); err != nil {
			t.Fatalf("truncate postgres: %v", err)
		}
	}
	box, err := auth.NewBox(cfg.AppSecret)
	if err != nil {
		t.Fatalf("box: %v", err)
	}
	fetcherClient := fetcher.New(cfg.FetchTimeout, cfg.MaxResponseBytes, cfg.MaxRedirects, true)
	application := app.New(store, fetcherClient, box, cfg, log.New(io.Discard, "", 0))
	if err := application.Start(ctx); err != nil {
		t.Fatalf("start app: %v", err)
	}
	manager, err := auth.NewManager(testPassword, store, cfg.SessionTTL)
	if err != nil {
		t.Fatalf("manager: %v", err)
	}
	api := httpapi.NewServer(application, manager, cfg, log.New(io.Discard, "", 0))
	server := httptest.NewServer(api.Handler())
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	env := &testEnv{server: server, client: client, app: application, store: store}
	t.Cleanup(func() {
		server.Close()
		application.Stop()
		_ = store.Close()
	})
	return env
}

type result struct {
	status  int
	body    []byte
	headers http.Header
}

func (e *testEnv) request(t *testing.T, method, path string, payload any, origin bool, headers map[string]string) result {
	t.Helper()
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
		body = bytes.NewReader(raw)
	}
	request, err := http.NewRequest(method, e.server.URL+path, body)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if origin && method != http.MethodGet {
		request.Header.Set("Origin", testOrigin)
	}
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response, err := e.client.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return result{status: response.StatusCode, body: raw, headers: response.Header}
}

func (e *testEnv) login(t *testing.T) {
	t.Helper()
	response := e.request(t, http.MethodPost, "/api/auth/login", map[string]string{"password": testPassword}, true, nil)
	if response.status != http.StatusOK {
		t.Fatalf("login status = %d body=%s", response.status, response.body)
	}
}

type feedResponse struct {
	ID                     string  `json:"id"`
	Title                  string  `json:"title"`
	Description            string  `json:"description"`
	ConfigVersion          int64   `json:"config_version"`
	OutputURL              string  `json:"output_url"`
	SnapshotReady          bool    `json:"snapshot_ready"`
	ItemCount              int     `json:"item_count"`
	PublishedConfigVersion int64   `json:"published_config_version"`
	LastPublishedAt        *string `json:"last_published_at"`
	LastJobStatus          string  `json:"last_job_status"`
	ActiveJob              *struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"active_job"`
	Sources []struct {
		ID            string `json:"id"`
		URL           string `json:"url"`
		Status        string `json:"status"`
		LastErrorCode string `json:"last_error_code"`
	} `json:"sources"`
}

func (e *testEnv) getFeed(t *testing.T, id string) feedResponse {
	t.Helper()
	response := e.request(t, http.MethodGet, "/api/feeds/"+id, nil, false, nil)
	if response.status != http.StatusOK {
		t.Fatalf("get feed = %d body=%s", response.status, response.body)
	}
	var feed feedResponse
	if err := json.Unmarshal(response.body, &feed); err != nil {
		t.Fatalf("decode feed: %v", err)
	}
	return feed
}

func (e *testEnv) waitFeed(t *testing.T, id string, want func(feedResponse) bool) feedResponse {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	var last feedResponse
	for time.Now().Before(deadline) {
		last = e.getFeed(t, id)
		if want(last) {
			return last
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("feed did not reach expected state: %+v", last)
	return last
}

func localFeedServer(t *testing.T) *httptest.Server {
	t.Helper()
	const body = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>Local &amp; Feed</title>
<item><title>Newest</title><link>https://example.com/items/2</link><guid>item-2</guid>
<pubDate>Wed, 01 May 2024 10:00:00 GMT</pubDate>
<description><![CDATA[<p>Hello <script>alert(1)</script> world</p>]]></description>
<enclosure url="https://cdn.example/2.mp3" type="audio/mpeg" length="42"/></item>
<item><title>Older</title><link>https://example.com/items/1</link><guid>item-1</guid>
<pubDate>Tue, 30 Apr 2024 10:00:00 GMT</pubDate><description>Older body</description></item>
</channel></rss>`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"local-v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"local-v1"`)
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestAPIEndToEnd(t *testing.T) {
	env := newTestEnv(t)
	feedServer := localFeedServer(t)

	// Health and readiness are public.
	if response := env.request(t, http.MethodGet, "/api/health", nil, false, nil); response.status != 200 {
		t.Fatalf("health = %d", response.status)
	}
	if response := env.request(t, http.MethodGet, "/api/ready", nil, false, nil); response.status != 200 {
		t.Fatalf("ready = %d body=%s", response.status, response.body)
	}
	if response := env.request(t, http.MethodGet, "/api/feeds", nil, false, nil); response.status != 401 {
		t.Fatalf("unauthenticated list = %d", response.status)
	}
	// CSRF: state-changing requests require a matching Origin.
	if response := env.request(t, http.MethodPost, "/api/auth/login", map[string]string{"password": testPassword}, false, nil); response.status != 403 {
		t.Fatalf("missing origin = %d", response.status)
	}
	if response := env.request(t, http.MethodPost, "/api/auth/login", map[string]string{"password": testPassword}, true,
		map[string]string{"Origin": "https://evil.example"}); response.status != 403 {
		t.Fatalf("bad origin = %d", response.status)
	}
	if response := env.request(t, http.MethodPost, "/api/auth/login", map[string]string{"password": "wrong password"}, true, nil); response.status != 401 {
		t.Fatalf("wrong password = %d", response.status)
	}
	env.login(t)
	if response := env.request(t, http.MethodGet, "/api/auth/session", nil, false, nil); response.status != 200 {
		t.Fatalf("session = %d", response.status)
	}

	sourceURL := feedServer.URL + "/feed.xml?token=secret-value"
	create := env.request(t, http.MethodPost, "/api/feeds", map[string]any{
		"title": "My Pod", "description": "Merged", "interval_minutes": 30, "max_items": 500,
		"sources": []map[string]string{{"url": sourceURL}},
	}, true, nil)
	if create.status != http.StatusCreated {
		t.Fatalf("create = %d body=%s", create.status, create.body)
	}
	var created feedResponse
	if err := json.Unmarshal(create.body, &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	if created.ConfigVersion != 1 || !strings.HasPrefix(created.OutputURL, testOrigin+"/rss/") || !strings.HasSuffix(created.OutputURL, ".xml") {
		t.Fatalf("created feed = %+v", created)
	}
	if !strings.Contains(created.Sources[0].URL, "secret-value") {
		t.Fatal("authenticated source URL should be returned in full")
	}

	ready := env.waitFeed(t, created.ID, func(feed feedResponse) bool {
		return feed.SnapshotReady && feed.ActiveJob == nil
	})
	if ready.LastJobStatus != "succeeded" {
		t.Fatalf("job status = %s", ready.LastJobStatus)
	}
	if ready.PublishedConfigVersion != 1 || ready.LastPublishedAt == nil {
		t.Fatalf("publish metadata = %+v", ready)
	}

	itemsResponse := env.request(t, http.MethodGet, "/api/feeds/"+created.ID+"/items?limit=1", nil, false, nil)
	if itemsResponse.status != 200 {
		t.Fatalf("items = %d body=%s", itemsResponse.status, itemsResponse.body)
	}
	var firstPage struct {
		Items []struct {
			ID          string `json:"id"`
			Title       string `json:"title"`
			SummaryHTML string `json:"summary_html"`
			SourceTitle string `json:"source_title"`
			SourceURL   string `json:"source_url"`
			Enclosure   *struct {
				URL string `json:"url"`
			} `json:"enclosure"`
		} `json:"items"`
		NextCursor    *string `json:"next_cursor"`
		SnapshotReady bool    `json:"snapshot_ready"`
		Generation    int64   `json:"generation"`
	}
	if err := json.Unmarshal(itemsResponse.body, &firstPage); err != nil {
		t.Fatalf("decode items: %v", err)
	}
	if !firstPage.SnapshotReady || firstPage.Generation != 1 || len(firstPage.Items) != 1 || firstPage.NextCursor == nil {
		t.Fatalf("first page = %+v", firstPage)
	}
	firstItem := firstPage.Items[0]
	if firstItem.Title != "Newest" || strings.Contains(firstItem.SummaryHTML, "script") {
		t.Fatalf("first item = %+v", firstItem)
	}
	if strings.Contains(firstItem.SourceURL, "secret-value") || !strings.HasSuffix(firstItem.SourceURL, "/feed.xml") {
		t.Fatalf("source URL not scrubbed: %s", firstItem.SourceURL)
	}
	if firstItem.Enclosure == nil || firstItem.Enclosure.URL != "https://cdn.example/2.mp3" {
		t.Fatalf("enclosure = %+v", firstItem.Enclosure)
	}
	secondPage := env.request(t, http.MethodGet, "/api/feeds/"+created.ID+"/items?limit=5&cursor="+url.QueryEscape(*firstPage.NextCursor), nil, false, nil)
	if secondPage.status != 200 {
		t.Fatalf("second page = %d", secondPage.status)
	}
	var page2 struct {
		Items []struct {
			Title string `json:"title"`
		} `json:"items"`
		NextCursor *string `json:"next_cursor"`
	}
	_ = json.Unmarshal(secondPage.body, &page2)
	if len(page2.Items) != 1 || page2.Items[0].Title != "Older" || page2.NextCursor != nil {
		t.Fatalf("second page = %+v", page2)
	}

	// Public RSS output and ETag behavior.
	rssPath := strings.TrimPrefix(created.OutputURL, testOrigin)
	rss := env.request(t, http.MethodGet, rssPath, nil, false, nil)
	if rss.status != 200 || !strings.HasPrefix(rss.headers.Get("Content-Type"), "application/rss+xml") {
		t.Fatalf("rss = %d %s", rss.status, rss.body)
	}
	if !strings.Contains(string(rss.body), "<title>My Pod</title>") {
		t.Fatalf("rss body:\n%s", rss.body)
	}
	var rssDoc struct {
		Channel struct {
			Title string `xml:"title"`
			Items []struct {
				Title       string `xml:"title"`
				Description string `xml:"description"`
			} `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.Unmarshal(rss.body, &rssDoc); err != nil {
		t.Fatalf("rss is not valid XML: %v", err)
	}
	if rssDoc.Channel.Items[0].Title != "Newest" || !strings.Contains(rssDoc.Channel.Items[0].Description, "Local &amp; Feed") ||
		strings.Contains(rssDoc.Channel.Items[0].Description, "secret-value") {
		t.Fatalf("rss description = %q", rssDoc.Channel.Items[0].Description)
	}
	etag := rss.headers.Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag")
	}
	notModified := env.request(t, http.MethodGet, rssPath, nil, false, map[string]string{"If-None-Match": etag})
	if notModified.status != 304 {
		t.Fatalf("conditional rss = %d", notModified.status)
	}

	// Manual refresh is de-duplicated while a job is active.
	refresh := env.request(t, http.MethodPost, "/api/feeds/"+created.ID+"/refresh", nil, true, nil)
	if refresh.status != 202 {
		t.Fatalf("refresh = %d body=%s", refresh.status, refresh.body)
	}
	var refreshBody struct {
		JobID  string `json:"job_id"`
		Status string `json:"status"`
	}
	_ = json.Unmarshal(refresh.body, &refreshBody)
	refresh2 := env.request(t, http.MethodPost, "/api/feeds/"+created.ID+"/refresh", nil, true, nil)
	var refresh2Body struct {
		JobID string `json:"job_id"`
	}
	_ = json.Unmarshal(refresh2.body, &refresh2Body)
	if refresh2.status != 202 || refresh2Body.JobID != refreshBody.JobID {
		t.Fatalf("duplicate refresh = %d %+v vs %s", refresh2.status, refresh2Body, refreshBody.JobID)
	}
	env.waitFeed(t, created.ID, func(feed feedResponse) bool { return feed.ActiveJob == nil && feed.LastJobStatus == "succeeded" })
	oldCursor := env.request(t, http.MethodGet, "/api/feeds/"+created.ID+"/items?limit=1&cursor="+url.QueryEscape(*firstPage.NextCursor), nil, false, nil)
	if oldCursor.status != http.StatusConflict || !strings.Contains(string(oldCursor.body), "snapshot_changed") {
		t.Fatalf("stale snapshot cursor = %d body=%s", oldCursor.status, oldCursor.body)
	}

	// Update with optimistic concurrency.
	updateBody := map[string]any{
		"title": "Renamed Pod", "description": "Updated", "interval_minutes": 30, "max_items": 500,
		"config_version": 1,
		"sources":        []map[string]string{{"id": created.Sources[0].ID, "url": sourceURL}},
	}
	update := env.request(t, http.MethodPut, "/api/feeds/"+created.ID, updateBody, true, nil)
	if update.status != 200 {
		t.Fatalf("update = %d body=%s", update.status, update.body)
	}
	var updated feedResponse
	_ = json.Unmarshal(update.body, &updated)
	if updated.Title != "Renamed Pod" || updated.ConfigVersion != 2 {
		t.Fatalf("updated = %+v", updated)
	}
	stale := env.request(t, http.MethodPut, "/api/feeds/"+created.ID, updateBody, true, nil)
	if stale.status != 409 || !strings.Contains(string(stale.body), "config_version_conflict") {
		t.Fatalf("stale update = %d body=%s", stale.status, stale.body)
	}
	env.waitFeed(t, created.ID, func(feed feedResponse) bool {
		return feed.SnapshotReady && feed.ActiveJob == nil && feed.PublishedConfigVersion == 2
	})
	rss = env.request(t, http.MethodGet, rssPath, nil, false, nil)
	if !strings.Contains(string(rss.body), "<title>Renamed Pod</title>") {
		t.Fatalf("RSS did not update:\n%s", rss.body)
	}

	// Token reset invalidates the old URL immediately.
	reset := env.request(t, http.MethodPost, "/api/feeds/"+created.ID+"/token/reset", nil, true, nil)
	if reset.status != 200 {
		t.Fatalf("reset = %d body=%s", reset.status, reset.body)
	}
	var resetBody struct {
		OutputURL string `json:"output_url"`
	}
	_ = json.Unmarshal(reset.body, &resetBody)
	if resetBody.OutputURL == created.OutputURL {
		t.Fatal("token was not rotated")
	}
	if old := env.request(t, http.MethodGet, rssPath, nil, false, nil); old.status != 404 {
		t.Fatalf("old token = %d", old.status)
	}
	newPath := strings.TrimPrefix(resetBody.OutputURL, testOrigin)
	if current := env.request(t, http.MethodGet, newPath, nil, false, nil); current.status != 200 {
		t.Fatalf("new token = %d", current.status)
	}

	// Listing and cursor.
	list := env.request(t, http.MethodGet, "/api/feeds?limit=1", nil, false, nil)
	var listed struct {
		Items      []feedResponse `json:"items"`
		NextCursor *string        `json:"next_cursor"`
	}
	_ = json.Unmarshal(list.body, &listed)
	if list.status != 200 || len(listed.Items) != 1 || listed.Items[0].ID != created.ID {
		t.Fatalf("list = %d %+v", list.status, listed)
	}

	// Logout invalidates the session.
	if logout := env.request(t, http.MethodPost, "/api/auth/logout", nil, true, nil); logout.status != 204 {
		t.Fatalf("logout = %d", logout.status)
	}
	if after := env.request(t, http.MethodGet, "/api/feeds", nil, false, nil); after.status != 401 {
		t.Fatalf("after logout = %d", after.status)
	}
	env.login(t)

	if deleted := env.request(t, http.MethodDelete, "/api/feeds/"+created.ID, nil, true, nil); deleted.status != 204 {
		t.Fatalf("delete = %d body=%s", deleted.status, deleted.body)
	}
	if gone := env.request(t, http.MethodGet, newPath, nil, false, nil); gone.status != 404 {
		t.Fatalf("RSS after delete = %d", gone.status)
	}
}

func TestAPIPartialAndInitialFailure(t *testing.T) {
	env := newTestEnv(t)
	feedServer := localFeedServer(t)
	env.login(t)

	partial := env.request(t, http.MethodPost, "/api/feeds", map[string]any{
		"title": "Partial", "sources": []map[string]string{
			{"url": feedServer.URL + "/feed.xml"},
			{"url": "http://127.0.0.1:1/unreachable.xml"},
		},
	}, true, nil)
	if partial.status != 201 {
		t.Fatalf("create partial = %d body=%s", partial.status, partial.body)
	}
	var partialFeed feedResponse
	_ = json.Unmarshal(partial.body, &partialFeed)
	done := env.waitFeed(t, partialFeed.ID, func(feed feedResponse) bool {
		return feed.ActiveJob == nil && feed.SnapshotReady && feed.LastJobStatus != ""
	})
	if done.LastJobStatus != "partial" {
		t.Fatalf("partial status = %s", done.LastJobStatus)
	}
	errorSources := 0
	for _, source := range done.Sources {
		if source.Status == "error" && source.LastErrorCode != "" {
			errorSources++
		}
	}
	if errorSources != 1 {
		t.Fatalf("source statuses = %+v", done.Sources)
	}
	if items := env.request(t, http.MethodGet, "/api/feeds/"+partialFeed.ID+"/items", nil, false, nil); items.status != 200 || !strings.Contains(string(items.body), "Newest") {
		t.Fatalf("partial items = %d %s", items.status, items.body)
	}

	failing := env.request(t, http.MethodPost, "/api/feeds", map[string]any{
		"title": "Failing", "sources": []map[string]string{{"url": "http://127.0.0.1:1/unreachable.xml"}},
	}, true, nil)
	if failing.status != 201 {
		t.Fatalf("create failing = %d body=%s", failing.status, failing.body)
	}
	var failingFeed feedResponse
	_ = json.Unmarshal(failing.body, &failingFeed)
	env.waitFeed(t, failingFeed.ID, func(feed feedResponse) bool {
		return feed.ActiveJob == nil && feed.LastJobStatus == "failed"
	})
	if !strings.HasPrefix(failingFeed.OutputURL, testOrigin+"/rss/") {
		t.Fatalf("missing output URL: %+v", failingFeed)
	}
	failingPath := strings.TrimPrefix(failingFeed.OutputURL, testOrigin)
	rss := env.request(t, http.MethodGet, failingPath, nil, false, nil)
	if rss.status != 503 || rss.headers.Get("Retry-After") != "30" {
		t.Fatalf("unpublished rss = %d retry=%q body=%s", rss.status, rss.headers.Get("Retry-After"), rss.body)
	}
	items := env.request(t, http.MethodGet, "/api/feeds/"+failingFeed.ID+"/items", nil, false, nil)
	if items.status != 200 || !strings.Contains(string(items.body), `"snapshot_ready":false`) {
		t.Fatalf("empty items = %d %s", items.status, items.body)
	}
}

func TestLoginRateLimit(t *testing.T) {
	env := newTestEnv(t)
	for i := 0; i < 5; i++ {
		response := env.request(t, http.MethodPost, "/api/auth/login", map[string]string{"password": "wrong"}, true, nil)
		if response.status != 401 {
			t.Fatalf("attempt %d = %d", i, response.status)
		}
	}
	blocked := env.request(t, http.MethodPost, "/api/auth/login", map[string]string{"password": testPassword}, true, nil)
	if blocked.status != 429 {
		t.Fatalf("rate limit = %d body=%s", blocked.status, blocked.body)
	}
}

func TestTokenEncryptionRoundTrip(t *testing.T) {
	box, err := auth.NewBox(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatalf("box: %v", err)
	}
	plaintext := "secret-token-" + base64.RawURLEncoding.EncodeToString([]byte("value"))
	encrypted, err := box.Encrypt(plaintext)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if strings.Contains(encrypted, plaintext) {
		t.Fatal("ciphertext contains plaintext")
	}
	decrypted, err := box.Decrypt(encrypted)
	if err != nil || decrypted != plaintext {
		t.Fatalf("decrypt = %q, %v", decrypted, err)
	}
	other, _ := auth.NewBox(bytes.Repeat([]byte{4}, 32))
	if _, err := other.Decrypt(encrypted); err == nil {
		t.Fatal("wrong key decrypted payload")
	}
}

func TestConfigChangeRaceAndDeleteRace(t *testing.T) {
	env := newTestEnv(t)
	slowServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(600 * time.Millisecond)
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><title>Slow Feed</title>
			<item><title>Slow Item</title><guid>slow-1</guid><pubDate>Wed, 01 May 2024 10:00:00 GMT</pubDate><description>Body</description></item>
			</channel></rss>`))
	}))
	defer slowServer.Close()
	env.login(t)

	create := env.request(t, http.MethodPost, "/api/feeds", map[string]any{
		"title": "Race", "sources": []map[string]string{{"url": slowServer.URL + "/slow.xml"}},
	}, true, nil)
	if create.status != 201 {
		t.Fatalf("create = %d body=%s", create.status, create.body)
	}
	var created feedResponse
	_ = json.Unmarshal(create.body, &created)

	update := env.request(t, http.MethodPut, "/api/feeds/"+created.ID, map[string]any{
		"title": "Race Updated", "description": "new", "interval_minutes": 30, "max_items": 500,
		"config_version": created.ConfigVersion,
		"sources":        []map[string]string{{"id": created.Sources[0].ID, "url": slowServer.URL + "/slow.xml"}},
	}, true, nil)
	if update.status != 200 {
		t.Fatalf("update = %d body=%s", update.status, update.body)
	}
	done := env.waitFeed(t, created.ID, func(feed feedResponse) bool {
		return feed.SnapshotReady && feed.ActiveJob == nil && feed.PublishedConfigVersion == 2
	})
	if done.Title != "Race Updated" {
		t.Fatalf("title = %s", done.Title)
	}
	rss := env.request(t, http.MethodGet, strings.TrimPrefix(done.OutputURL, testOrigin), nil, false, nil)
	if rss.status != 200 || !strings.Contains(string(rss.body), "<title>Race Updated</title>") {
		t.Fatalf("rss after race = %d %s", rss.status, rss.body)
	}

	// Deleting a feed while its first job is running must not resurrect it.
	create = env.request(t, http.MethodPost, "/api/feeds", map[string]any{
		"title": "Race Delete", "sources": []map[string]string{{"url": slowServer.URL + "/slow2.xml"}},
	}, true, nil)
	if create.status != 201 {
		t.Fatalf("create delete = %d", create.status)
	}
	var deleting feedResponse
	_ = json.Unmarshal(create.body, &deleting)
	if response := env.request(t, http.MethodDelete, "/api/feeds/"+deleting.ID, nil, true, nil); response.status != 204 {
		t.Fatalf("delete = %d", response.status)
	}
	if response := env.request(t, http.MethodGet, "/api/feeds/"+deleting.ID, nil, false, nil); response.status != 404 {
		t.Fatalf("deleted feed = %d", response.status)
	}
	time.Sleep(1200 * time.Millisecond)
	list := env.request(t, http.MethodGet, "/api/feeds", nil, false, nil)
	if strings.Contains(string(list.body), deleting.ID) {
		t.Fatalf("deleted feed resurrected: %s", list.body)
	}
}

func TestAPIEmptySourceAndInvalidXML(t *testing.T) {
	env := newTestEnv(t)
	env.login(t)

	emptyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><title>Empty Feed</title></channel></rss>`))
	}))
	defer emptyServer.Close()
	create := env.request(t, http.MethodPost, "/api/feeds", map[string]any{
		"title": "Empty", "sources": []map[string]string{{"url": emptyServer.URL + "/empty.xml"}},
	}, true, nil)
	if create.status != 201 {
		t.Fatalf("create empty = %d body=%s", create.status, create.body)
	}
	var emptyFeed feedResponse
	_ = json.Unmarshal(create.body, &emptyFeed)
	emptyDone := env.waitFeed(t, emptyFeed.ID, func(feed feedResponse) bool {
		return feed.SnapshotReady && feed.ActiveJob == nil
	})
	if emptyDone.LastJobStatus != "succeeded" || emptyDone.ItemCount != 0 {
		t.Fatalf("empty feed result = %+v", emptyDone)
	}
	emptyItems := env.request(t, http.MethodGet, "/api/feeds/"+emptyFeed.ID+"/items", nil, false, nil)
	if emptyItems.status != 200 || !strings.Contains(string(emptyItems.body), `"snapshot_ready":true`) {
		t.Fatalf("empty items = %d %s", emptyItems.status, emptyItems.body)
	}
	emptyRSS := env.request(t, http.MethodGet, strings.TrimPrefix(emptyDone.OutputURL, testOrigin), nil, false, nil)
	if emptyRSS.status != 200 || strings.Contains(string(emptyRSS.body), "<item>") {
		t.Fatalf("empty rss = %d %s", emptyRSS.status, emptyRSS.body)
	}

	invalidServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<rss><channel><item><title>broken</title></channel>`))
	}))
	defer invalidServer.Close()
	create = env.request(t, http.MethodPost, "/api/feeds", map[string]any{
		"title": "Invalid", "sources": []map[string]string{{"url": invalidServer.URL + "/bad.xml"}},
	}, true, nil)
	if create.status != 201 {
		t.Fatalf("create invalid = %d body=%s", create.status, create.body)
	}
	var invalidFeed feedResponse
	_ = json.Unmarshal(create.body, &invalidFeed)
	invalidDone := env.waitFeed(t, invalidFeed.ID, func(feed feedResponse) bool {
		return feed.ActiveJob == nil && feed.LastJobStatus == "failed"
	})
	if invalidDone.SnapshotReady || invalidDone.Sources[0].LastErrorCode != "source_invalid_xml" {
		t.Fatalf("invalid feed result = %+v", invalidDone)
	}
}
