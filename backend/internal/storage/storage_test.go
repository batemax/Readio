package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	var store *Store
	var err error
	if dsn := os.Getenv("TEST_POSTGRES_DSN"); dsn != "" {
		store, err = Open(ctx, "postgres", "", dsn)
		if err != nil {
			t.Fatalf("open postgres store: %v", err)
		}
		if err := store.Migrate(ctx); err != nil {
			t.Fatalf("migrate postgres: %v", err)
		}
		if _, err := store.DB().ExecContext(ctx, `TRUNCATE merge_feeds, sessions CASCADE`); err != nil {
			t.Fatalf("truncate postgres: %v", err)
		}
	} else {
		store, err = Open(ctx, "sqlite", filepath.Join(t.TempDir(), "readio.db"), "")
		if err != nil {
			t.Fatalf("open store: %v", err)
		}
		if err := store.Migrate(ctx); err != nil {
			t.Fatalf("migrate: %v", err)
		}
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("second migrate must be a no-op: %v", err)
	}
	return store
}

func createTestFeed(t *testing.T, store *Store, title string, now int64) *FeedDetails {
	t.Helper()
	details, err := store.CreateFeed(context.Background(), CreateFeedParams{
		ID: "feed-" + title, Title: title, Description: "desc", IntervalMinutes: 30, MaxItems: 2,
		TokenHash: tokenHash(title), TokenCiphertext: "cipher-" + title,
		Now: now, Sources: []CreateSourceParams{
			{ID: "src-1-" + title, URL: "https://example.com/a.xml", URLHash: strings.Repeat("a", 64)},
			{ID: "src-2-" + title, URL: "https://example.com/b.xml", URLHash: strings.Repeat("b", 64)},
		},
		JobID: "job-create-" + title,
	})
	if err != nil {
		t.Fatalf("create feed: %v", err)
	}
	return details
}

func tokenHash(title string) string {
	sum := sha256.Sum256([]byte("token-" + title))
	return hex.EncodeToString(sum[:])
}

func TestFeedCRUDAndVersioning(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Now().UnixMilli()
	details := createTestFeed(t, store, "one", now)
	if len(details.Sources) != 2 {
		t.Fatalf("sources = %d", len(details.Sources))
	}
	if details.ActiveJob == nil || details.ActiveJob.TriggerKind != "create" || details.ActiveJob.Status != "queued" {
		t.Fatalf("active job = %+v", details.ActiveJob)
	}
	if details.Snapshot != nil || details.PublishedConfigVersion != 0 {
		t.Fatalf("unexpected snapshot: %+v", details.Snapshot)
	}

	same, err := store.EnsureActiveJob(ctx, details.ID, "manual", now+1)
	if err != nil {
		t.Fatalf("EnsureActiveJob: %v", err)
	}
	if same.ID != details.ActiveJob.ID {
		t.Fatalf("duplicate active job: %s vs %s", same.ID, details.ActiveJob.ID)
	}

	oldVersion := details.ConfigVersion
	_, err = store.UpdateFeed(ctx, UpdateFeedParams{
		ID: details.ID, ConfigVersion: oldVersion + 1, Title: "stale", IntervalMinutes: 30, MaxItems: 2, Now: now + 2,
		Sources: []UpdateSourceParams{{ID: details.Sources[0].ID, URL: details.Sources[0].URL, URLHash: details.Sources[0].URLHash}},
	})
	if err != ErrStaleVersion {
		t.Fatalf("expected stale version, got %v", err)
	}

	updated, err := store.UpdateFeed(ctx, UpdateFeedParams{
		ID: details.ID, ConfigVersion: oldVersion, Title: "renamed", Description: "new", IntervalMinutes: 15, MaxItems: 3,
		Now: now + 3,
		Sources: []UpdateSourceParams{
			{ID: details.Sources[1].ID, URL: details.Sources[1].URL, URLHash: details.Sources[1].URLHash},
			{URL: "https://example.com/c.xml", URLHash: strings.Repeat("c", 64)},
		},
	})
	if err != nil {
		t.Fatalf("update feed: %v", err)
	}
	if updated.Title != "renamed" || updated.IntervalMinutes != 15 || updated.ConfigVersion != oldVersion+1 {
		t.Fatalf("updated = %+v", updated)
	}
	if len(updated.Sources) != 2 || updated.Sources[0].ID != details.Sources[1].ID {
		t.Fatalf("source reconciliation failed: %+v", updated.Sources)
	}

	// Replacing a URL must create a new source identity.
	replaced, err := store.UpdateFeed(ctx, UpdateFeedParams{
		ID: details.ID, ConfigVersion: updated.ConfigVersion, Title: "renamed", IntervalMinutes: 15, MaxItems: 3,
		Now:     now + 4,
		Sources: []UpdateSourceParams{{ID: updated.Sources[0].ID, URL: "https://example.com/changed.xml", URLHash: strings.Repeat("d", 64)}},
	})
	if err != nil {
		t.Fatalf("replace source: %v", err)
	}
	if len(replaced.Sources) != 1 || replaced.Sources[0].ID == updated.Sources[0].ID {
		t.Fatalf("source URL replacement should allocate a new id: %+v", replaced.Sources)
	}

	if err := store.DeleteFeed(ctx, details.ID); err != nil {
		t.Fatalf("delete feed: %v", err)
	}
	if _, err := store.GetFeed(ctx, details.ID); err != ErrNotFound {
		t.Fatalf("expected not found, got %v", err)
	}
}

func TestSourceCacheMergeAndTruncate(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Now().UnixMilli()
	details := createTestFeed(t, store, "cache", now)
	sourceID := details.Sources[0].ID

	items := []Item{
		{ID: "i1", IdentityKey: strings.Repeat("1", 64), Title: "old", PublishedAt: 1000, FirstSeenAt: now, PublishedExplicit: true},
		{ID: "i2", IdentityKey: strings.Repeat("2", 64), Title: "new", PublishedAt: 3000, FirstSeenAt: now, PublishedExplicit: true},
		{ID: "i3", IdentityKey: strings.Repeat("3", 64), Title: "mid", PublishedAt: 2000, FirstSeenAt: now, PublishedExplicit: true},
	}
	if _, err := store.CacheSourceResult(ctx, CacheSourceParams{
		FeedID: details.ID, SourceID: sourceID, ConfigVersion: 1, SourceTitle: "Source A",
		Items: items, MaxItems: 2, Now: now,
	}); err != nil {
		t.Fatalf("cache source: %v", err)
	}
	merged, err := store.LoadMergeItems(ctx, details.ID)
	if err != nil {
		t.Fatalf("load items: %v", err)
	}
	if len(merged) != 2 || merged[0].Title != "new" || merged[1].Title != "mid" {
		t.Fatalf("truncation failed: %+v", merged)
	}

	// Fallback publication time must not move on refresh.
	if _, err := store.CacheSourceResult(ctx, CacheSourceParams{
		FeedID: details.ID, SourceID: sourceID, ConfigVersion: 1, SourceTitle: "Source A",
		Items:    []Item{{ID: "i2", IdentityKey: strings.Repeat("2", 64), Title: "newer summary", PublishedAt: now + 5000, FirstSeenAt: now + 5000, PublishedExplicit: true}},
		MaxItems: 2, Now: now + 10,
	}); err != nil {
		t.Fatalf("update cache: %v", err)
	}
	merged, err = store.LoadMergeItems(ctx, details.ID)
	if err != nil {
		t.Fatalf("load items: %v", err)
	}
	if merged[0].Title != "newer summary" || merged[0].FirstSeenAt != now {
		t.Fatalf("first_seen changed: %+v", merged[0])
	}

	if _, err := store.CacheSourceResult(ctx, CacheSourceParams{
		FeedID: details.ID, SourceID: sourceID, ConfigVersion: 1, SourceTitle: "Source A",
		Items:    []Item{{ID: "i4", IdentityKey: strings.Repeat("4", 64), Title: "fallback", PublishedAt: now + 6000, FirstSeenAt: now + 6000}},
		MaxItems: 2, Now: now + 20,
	}); err != nil {
		t.Fatalf("cache fallback: %v", err)
	}
	merged, err = store.LoadMergeItems(ctx, details.ID)
	if err != nil {
		t.Fatalf("load fallback: %v", err)
	}
	if merged[0].Title != "fallback" || merged[0].PublishedAt != now+6000 {
		t.Fatalf("fallback published = %+v", merged[0])
	}
	if err := store.UpdateSourceNotModified(ctx, details.ID, sourceID, 1, now+30); err != nil {
		t.Fatalf("not modified: %v", err)
	}
	if err := store.UpdateSourceFailure(ctx, details.ID, sourceID, 1, "source_timeout", now+40); err != nil {
		t.Fatalf("failure: %v", err)
	}
	feed, err := store.GetFeed(ctx, details.ID)
	if err != nil {
		t.Fatalf("get feed: %v", err)
	}
	if feed.Sources[0].Status != "error" || feed.Sources[0].LastErrorCode != "source_timeout" {
		t.Fatalf("source status: %+v", feed.Sources[0])
	}
	if err := store.UpdateSourceNotModified(ctx, details.ID, sourceID, 2, now+50); err != ErrStaleVersion {
		t.Fatalf("expected stale, got %v", err)
	}
}

func TestSnapshotsAndPagination(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Now().UnixMilli()
	details := createTestFeed(t, store, "snap", now)
	job := details.ActiveJob
	items := []Item{
		{IdentityKey: strings.Repeat("a", 64), Title: "one", PublishedAt: 3000, SourceTitle: "S", SourceURL: "https://example.com/feed"},
		{IdentityKey: strings.Repeat("b", 64), Title: "two", PublishedAt: 2000, SourceTitle: "S", SourceURL: "https://example.com/feed"},
		{IdentityKey: strings.Repeat("c", 64), Title: "three", PublishedAt: 1000, SourceTitle: "S", SourceURL: "https://example.com/feed"},
	}
	published, err := store.Publish(ctx, PublishParams{
		FeedID: details.ID, ConfigVersion: 1, JobID: job.ID, RSSXML: "<rss/>", ContentHash: strings.Repeat("f", 64),
		PublishedAt: now + 10, NextFetchAt: now + 1000, Items: items, JobStatus: "succeeded", Succeeded: 2,
	})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if published.Generation != 1 {
		t.Fatalf("generation = %d", published.Generation)
	}
	snapshot, err := store.GetSnapshot(ctx, details.ID)
	if err != nil {
		t.Fatalf("get snapshot: %v", err)
	}
	if snapshot.ItemCount != 3 || snapshot.ConfigVersion != 1 {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	page, err := store.SnapshotItems(ctx, details.ID, 1, 0, 2)
	if err != nil {
		t.Fatalf("items: %v", err)
	}
	if len(page.Items) != 2 || !page.HasMore || page.NextCursor != 2 {
		t.Fatalf("page = %+v", page)
	}
	second, err := store.SnapshotItems(ctx, details.ID, 1, page.NextCursor, 2)
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	if len(second.Items) != 1 || second.HasMore || second.Items[0].Title != "three" {
		t.Fatalf("second page = %+v", second)
	}
	if _, err := store.SnapshotItems(ctx, details.ID, 99, 0, 2); err != ErrSnapshotChanged {
		t.Fatalf("expected snapshot changed, got %v", err)
	}

	// A stale config version must not overwrite the published snapshot.
	_, err = store.Publish(ctx, PublishParams{
		FeedID: details.ID, ConfigVersion: 2, JobID: job.ID, RSSXML: "<rss/>", ContentHash: strings.Repeat("e", 64),
		PublishedAt: now + 20, NextFetchAt: now + 2000, Items: items[:1], JobStatus: "succeeded", Succeeded: 1,
	})
	if err != ErrStaleVersion {
		t.Fatalf("expected stale version, got %v", err)
	}

	if _, err := store.UpdateFeed(ctx, UpdateFeedParams{
		ID: details.ID, ConfigVersion: 1, Title: "snap", IntervalMinutes: 30, MaxItems: 2, Now: now + 30,
		Sources: []UpdateSourceParams{{ID: details.Sources[0].ID, URL: details.Sources[0].URL, URLHash: details.Sources[0].URLHash}},
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	active, err := store.GetActiveJob(ctx, details.ID)
	if err != nil || active == nil || active.ConfigVersion != 2 {
		t.Fatalf("new active job = %+v %v", active, err)
	}
	if _, err := store.Publish(ctx, PublishParams{
		FeedID: details.ID, ConfigVersion: 2, JobID: active.ID, RSSXML: "<rss/>", ContentHash: strings.Repeat("d", 64),
		PublishedAt: now + 40, NextFetchAt: now + 3000, Items: items, JobStatus: "succeeded", Succeeded: 1,
	}); err != nil {
		t.Fatalf("publish v2: %v", err)
	}
	snapshot, _ = store.GetSnapshot(ctx, details.ID)
	if snapshot.Generation != 2 || snapshot.ConfigVersion != 2 {
		t.Fatalf("second snapshot = %+v", snapshot)
	}
}

func TestTokensSessionsAndRecovery(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Now().UnixMilli()
	details := createTestFeed(t, store, "tok", now)
	if err := store.ResetToken(ctx, details.ID, strings.Repeat("9", 64), "new-cipher", now+1); err != nil {
		t.Fatalf("reset token: %v", err)
	}
	if _, err := store.GetFeedByTokenHash(ctx, strings.Repeat("9", 64)); err != nil {
		t.Fatalf("new token lookup: %v", err)
	}
	if _, err := store.GetFeedByTokenHash(ctx, details.TokenHash); err != ErrNotFound {
		t.Fatalf("old token should be gone, got %v", err)
	}

	if err := store.CreateSession(ctx, strings.Repeat("5", 64), now, now+1000); err != nil {
		t.Fatalf("create session: %v", err)
	}
	valid, err := store.SessionValid(ctx, strings.Repeat("5", 64), now+500)
	if err != nil || !valid {
		t.Fatalf("session should be valid: %v %v", valid, err)
	}
	valid, err = store.SessionValid(ctx, strings.Repeat("5", 64), now+1001)
	if err != nil || valid {
		t.Fatalf("expired session: %v %v", valid, err)
	}
	if err := store.CreateSession(ctx, strings.Repeat("6", 64), now, now+1000); err != nil {
		t.Fatalf("create session: %v", err)
	}
	if err := store.ClearSessions(ctx); err != nil {
		t.Fatalf("clear sessions: %v", err)
	}
	valid, _ = store.SessionValid(ctx, strings.Repeat("6", 64), now+1)
	if valid {
		t.Fatal("cleared session remains valid")
	}

	if err := store.StartJob(ctx, details.ActiveJob.ID, now+2); err != nil {
		t.Fatalf("start job: %v", err)
	}
	count, err := store.RecoverRunningJobs(ctx, now+3)
	if err != nil || count != 1 {
		t.Fatalf("recover = %d, %v", count, err)
	}
	job, err := store.GetJob(ctx, details.ActiveJob.ID)
	if err != nil {
		t.Fatalf("get job: %v", err)
	}
	if job.Status != "interrupted" || job.FinishedAt == 0 {
		t.Fatalf("recovered job = %+v", job)
	}
	created, err := store.EnqueueDueJobs(ctx, now+4, 10)
	if err != nil {
		t.Fatalf("enqueue due: %v", err)
	}
	if created != 1 {
		t.Fatalf("enqueued = %d", created)
	}
	active, err := store.GetActiveJob(ctx, details.ID)
	if err != nil || active == nil || active.TriggerKind != "scheduled" {
		t.Fatalf("scheduled job = %+v %v", active, err)
	}
	if _, err := store.EnqueueDueJobs(ctx, now+5, 10); err != nil {
		t.Fatalf("enqueue again: %v", err)
	}
}

func TestListCursorAndCascade(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	base := time.Now().UnixMilli()
	for i := 0; i < 3; i++ {
		createTestFeed(t, store, []string{"aa", "bb", "cc"}[i], base+int64(i)*1000)
	}
	first, more, err := store.ListFeeds(ctx, 2, nil)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(first) != 2 || !more {
		t.Fatalf("first page = %d more=%v", len(first), more)
	}
	cursor := &FeedCursor{CreatedAt: first[1].CreatedAt, ID: first[1].ID}
	second, more, err := store.ListFeeds(ctx, 2, cursor)
	if err != nil {
		t.Fatalf("list second: %v", err)
	}
	if len(second) != 1 || more {
		t.Fatalf("second page = %d more=%v", len(second), more)
	}
	if second[0].ID != "feed-aa" {
		t.Fatalf("second page id = %s", second[0].ID)
	}

	var count int
	_ = store.queryRow(ctx, store.db, `SELECT COUNT(*) FROM refresh_jobs WHERE feed_id=?`, first[0].ID).Scan(&count)
	if count != 1 {
		t.Fatalf("jobs before delete = %d", count)
	}
	if err := store.DeleteFeed(ctx, first[0].ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	_ = store.queryRow(ctx, store.db, `SELECT COUNT(*) FROM sources WHERE feed_id=?`, first[0].ID).Scan(&count)
	if count != 0 {
		t.Fatalf("sources after delete = %d", count)
	}
	_ = store.queryRow(ctx, store.db, `SELECT COUNT(*) FROM refresh_jobs WHERE feed_id=?`, first[0].ID).Scan(&count)
	if count != 0 {
		t.Fatalf("jobs after delete = %d", count)
	}
}

func TestLowerMaxItemsTruncatesCacheImmediately(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Now().UnixMilli()
	details, err := store.CreateFeed(ctx, CreateFeedParams{
		ID: "feed-lower", Title: "lower", IntervalMinutes: 30, MaxItems: 3,
		TokenHash: tokenHash("lower-token"), TokenCiphertext: "cipher",
		Now: now, Sources: []CreateSourceParams{{ID: "src-lower", URL: "https://example.com/feed.xml", URLHash: strings.Repeat("e", 64)}},
		JobID: "job-lower",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	sourceID := details.Sources[0].ID
	items := []Item{
		{ID: "l1", IdentityKey: strings.Repeat("1", 64), Title: "one", PublishedAt: 1000, FirstSeenAt: now, PublishedExplicit: true},
		{ID: "l2", IdentityKey: strings.Repeat("2", 64), Title: "two", PublishedAt: 2000, FirstSeenAt: now, PublishedExplicit: true},
		{ID: "l3", IdentityKey: strings.Repeat("3", 64), Title: "three", PublishedAt: 3000, FirstSeenAt: now, PublishedExplicit: true},
	}
	if _, err := store.CacheSourceResult(ctx, CacheSourceParams{
		FeedID: details.ID, SourceID: sourceID, ConfigVersion: 1, SourceTitle: "Source", Items: items, MaxItems: 3, Now: now,
	}); err != nil {
		t.Fatalf("cache: %v", err)
	}
	if _, err := store.UpdateFeed(ctx, UpdateFeedParams{
		ID: details.ID, ConfigVersion: 1, Title: "lower", IntervalMinutes: 30, MaxItems: 1, Now: now + 1,
		Sources: []UpdateSourceParams{{ID: sourceID, URL: "https://example.com/feed.xml", URLHash: strings.Repeat("e", 64)}},
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	merged, err := store.LoadMergeItems(ctx, details.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(merged) != 1 || merged[0].Title != "three" {
		t.Fatalf("cache not truncated: %+v", merged)
	}
}
