// Package app coordinates storage, fetching, merging and scheduling.
package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"readio/backend/internal/auth"
	"readio/backend/internal/config"
	"readio/backend/internal/feed"
	"readio/backend/internal/fetcher"
	"readio/backend/internal/storage"
)

// ValidationError maps invalid fields to stable machine-readable codes.
type ValidationError struct {
	Fields map[string]string
}

func (e *ValidationError) Error() string { return "validation failed" }

type SourceInput struct {
	ID  string
	URL string
}

type FeedInput struct {
	Title           string
	Description     string
	IntervalMinutes int
	MaxItems        int
	Sources         []SourceInput
}

type App struct {
	Store   *storage.Store
	Fetcher *fetcher.Fetcher
	Box     *auth.Box
	Config  config.Config
	Logger  *log.Logger

	wake      chan struct{}
	sourceSem chan struct{}
	ready     atomic.Bool

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	once   sync.Once
}

func New(store *storage.Store, f *fetcher.Fetcher, box *auth.Box, cfg config.Config, logger *log.Logger) *App {
	if logger == nil {
		logger = log.Default()
	}
	if cfg.SourceFetchConcurrency <= 0 {
		cfg.SourceFetchConcurrency = 4
	}
	if cfg.JobConcurrency <= 0 {
		cfg.JobConcurrency = 4
	}
	if cfg.SchedulerInterval <= 0 {
		cfg.SchedulerInterval = 15 * time.Second
	}
	if cfg.SessionCleanupInterval <= 0 {
		cfg.SessionCleanupInterval = time.Hour
	}
	return &App{
		Store: store, Fetcher: f, Box: box, Config: cfg, Logger: logger,
		wake:      make(chan struct{}, 1),
		sourceSem: make(chan struct{}, cfg.SourceFetchConcurrency),
	}
}

func (a *App) Ready() bool { return a.ready.Load() }

// Start recovers interrupted jobs, clears old sessions and starts scheduler and
// worker loops. The context passed to Stop cancels all network work.
func (a *App) Start(ctx context.Context) error {
	a.ctx, a.cancel = context.WithCancel(ctx)
	now := time.Now().UnixMilli()
	if _, err := a.Store.RecoverRunningJobs(a.ctx, now); err != nil {
		return fmt.Errorf("recover running jobs: %w", err)
	}
	if err := a.Store.ClearSessions(a.ctx); err != nil {
		return fmt.Errorf("clear sessions: %w", err)
	}
	if _, err := a.Store.EnqueueDueJobs(a.ctx, now, 100); err != nil {
		return fmt.Errorf("enqueue due jobs: %w", err)
	}
	a.wg.Add(3)
	go a.schedulerLoop()
	go a.workerLoop()
	go a.sessionLoop()
	a.ready.Store(true)
	a.Wake()
	return nil
}

func (a *App) Stop() {
	a.once.Do(func() {
		a.ready.Store(false)
		if a.cancel != nil {
			a.cancel()
		}
		a.wg.Wait()
	})
}

func (a *App) Wake() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *App) schedulerLoop() {
	defer a.wg.Done()
	ticker := time.NewTicker(a.Config.SchedulerInterval)
	defer ticker.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-ticker.C:
			if count, err := a.Store.EnqueueDueJobs(a.ctx, time.Now().UnixMilli(), 100); err != nil {
				a.Logger.Printf("scheduler: enqueue due jobs: %v", err)
			} else if count > 0 {
				a.Wake()
			}
		}
	}
}

func (a *App) sessionLoop() {
	defer a.wg.Done()
	ticker := time.NewTicker(a.Config.SessionCleanupInterval)
	defer ticker.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-ticker.C:
			if _, err := a.Store.PurgeExpiredSessions(a.ctx, time.Now().UnixMilli()); err != nil {
				a.Logger.Printf("sessions: purge expired: %v", err)
			}
		}
	}
}

func (a *App) workerLoop() {
	defer a.wg.Done()
	sem := make(chan struct{}, max(1, a.Config.JobConcurrency))
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-a.wake:
		case <-time.After(2 * time.Second):
		}
		for {
			select {
			case sem <- struct{}{}:
			default:
				goto wait
			}
			job, err := a.Store.ClaimQueuedJob(a.ctx, time.Now().UnixMilli())
			if err != nil {
				<-sem
				if !errors.Is(err, storage.ErrNothingDue) && !errors.Is(err, storage.ErrConflict) && !errors.Is(err, context.Canceled) {
					a.Logger.Printf("worker: claim job: %v", err)
				}
				goto wait
			}
			a.wg.Add(1)
			go func() {
				defer a.wg.Done()
				defer func() { <-sem }()
				a.runJob(a.ctx, job)
			}()
		}
	wait:
	}
}

func (a *App) OutputURL(f storage.Feed) (string, error) {
	token, err := a.Box.Decrypt(f.TokenCiphertext)
	if err != nil {
		return "", fmt.Errorf("decrypt feed token: %w", err)
	}
	return strings.TrimSuffix(a.Config.PublicBaseURL, "/") + "/rss/" + token + ".xml", nil
}

func (a *App) PreviewURL(feedID string) string {
	return strings.TrimSuffix(a.Config.PublicBaseURL, "/") + "/feeds/" + feedID
}

func (a *App) CreateFeed(ctx context.Context, input FeedInput) (*storage.FeedDetails, error) {
	params, err := a.validateInput(ctx, input)
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	token, hash, err := auth.NewFeedToken()
	if err != nil {
		return nil, err
	}
	ciphertext, err := a.Box.Encrypt(token)
	if err != nil {
		return nil, err
	}
	created, err := a.Store.CreateFeed(ctx, storage.CreateFeedParams{
		ID:              uuid.NewString(),
		Title:           params.Title,
		Description:     params.Description,
		IntervalMinutes: params.IntervalMinutes,
		MaxItems:        params.MaxItems,
		TokenHash:       hash,
		TokenCiphertext: ciphertext,
		Now:             now,
		Sources:         params.Sources,
		JobID:           uuid.NewString(),
	})
	if err != nil {
		return nil, err
	}
	a.Wake()
	return created, nil
}

func (a *App) UpdateFeed(ctx context.Context, id string, configVersion int64, input FeedInput) (*storage.FeedDetails, error) {
	params, err := a.validateInput(ctx, input)
	if err != nil {
		return nil, err
	}
	updated, err := a.Store.UpdateFeed(ctx, storage.UpdateFeedParams{
		ID: id, ConfigVersion: configVersion, Title: params.Title, Description: params.Description,
		IntervalMinutes: params.IntervalMinutes, MaxItems: params.MaxItems, Now: time.Now().UnixMilli(),
		JobID: uuid.NewString(), Sources: params.updateSources,
	})
	if err != nil {
		return nil, err
	}
	a.Wake()
	return updated, nil
}

type validatedInput struct {
	Title           string
	Description     string
	IntervalMinutes int
	MaxItems        int
	Sources         []storage.CreateSourceParams
	updateSources   []storage.UpdateSourceParams
}

func (a *App) validateInput(ctx context.Context, input FeedInput) (validatedInput, error) {
	fields := map[string]string{}
	title := strings.TrimSpace(input.Title)
	if count := utf8.RuneCountInString(title); count < 1 || count > 120 {
		fields["title"] = "out_of_range"
	}
	description := strings.TrimSpace(input.Description)
	if utf8.RuneCountInString(description) > 2000 {
		fields["description"] = "too_long"
	}
	interval := input.IntervalMinutes
	if interval == 0 {
		interval = a.Config.DefaultFetchIntervalMins
	}
	if interval < 5 || interval > 10080 {
		fields["interval_minutes"] = "out_of_range"
	}
	maxItems := input.MaxItems
	if maxItems == 0 {
		maxItems = a.Config.DefaultMaxItems
	}
	if maxItems < 1 || maxItems > 5000 {
		fields["max_items"] = "out_of_range"
	}
	if len(input.Sources) < 1 || len(input.Sources) > 100 {
		fields["sources"] = "out_of_range"
	}

	result := validatedInput{Title: title, Description: description, IntervalMinutes: interval, MaxItems: maxItems}
	seen := map[string]bool{}
	for index, source := range input.Sources {
		normalized, err := a.Fetcher.ValidateURL(ctx, source.URL)
		if err != nil {
			fields[fmt.Sprintf("sources.%d.url", index)] = "invalid_url"
			continue
		}
		if utf8.RuneCountInString(normalized) > 4096 {
			fields[fmt.Sprintf("sources.%d.url", index)] = "too_long"
			continue
		}
		if seen[normalized] {
			fields[fmt.Sprintf("sources.%d.url", index)] = "duplicate_url"
			continue
		}
		seen[normalized] = true
		hash := sha256.Sum256([]byte(normalized))
		result.Sources = append(result.Sources, storage.CreateSourceParams{
			URL: normalized, URLHash: hex.EncodeToString(hash[:]),
		})
		result.updateSources = append(result.updateSources, storage.UpdateSourceParams{
			ID: source.ID, URL: normalized, URLHash: hex.EncodeToString(hash[:]),
		})
	}
	if len(fields) > 0 {
		return validatedInput{}, &ValidationError{Fields: fields}
	}
	return result, nil
}

func (a *App) GetJob(ctx context.Context, id string) (*storage.Job, error) {
	return a.Store.GetJob(ctx, id)
}

// ResetToken revokes the previous public RSS URL immediately and returns the
// new URL. Existing snapshots remain readable through the new token.
func (a *App) ResetToken(ctx context.Context, feedID string) (string, error) {
	token, hash, err := auth.NewFeedToken()
	if err != nil {
		return "", err
	}
	ciphertext, err := a.Box.Encrypt(token)
	if err != nil {
		return "", err
	}
	if err := a.Store.ResetToken(ctx, feedID, hash, ciphertext, time.Now().UnixMilli()); err != nil {
		return "", err
	}
	return strings.TrimSuffix(a.Config.PublicBaseURL, "/") + "/rss/" + token + ".xml", nil
}

func (a *App) Refresh(ctx context.Context, feedID string) (*storage.Job, error) {
	job, err := a.Store.EnsureActiveJob(ctx, feedID, "manual", time.Now().UnixMilli())
	if err != nil {
		return nil, err
	}
	a.Wake()
	return job, nil
}

func (a *App) runJob(ctx context.Context, job *storage.Job) {
	details, err := a.Store.GetFeed(ctx, job.FeedID)
	if errors.Is(err, storage.ErrNotFound) {
		return
	}
	if err != nil {
		a.Logger.Printf("job %s: load feed: %v", job.ID, err)
		return
	}
	if details.ConfigVersion != job.ConfigVersion {
		a.interrupt(job)
		return
	}
	type outcome struct {
		sourceID   string
		status     string
		httpStatus int
		errorCode  string
		itemCount  int
		stale      bool
	}
	results := make(chan outcome, len(details.Sources))
	var wg sync.WaitGroup
	for _, source := range details.Sources {
		source := source
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case a.sourceSem <- struct{}{}:
			case <-ctx.Done():
				results <- outcome{sourceID: source.ID, status: "interrupted", stale: true}
				return
			}
			defer func() { <-a.sourceSem }()
			results <- a.fetchSource(ctx, details.Feed, job, source)
		}()
	}
	wg.Wait()
	close(results)

	succeeded, failed := 0, 0
	lastError := ""
	stale := false
	for result := range results {
		if result.stale {
			stale = true
		}
		switch result.status {
		case "succeeded":
			succeeded++
		case "failed":
			failed++
			if lastError == "" {
				lastError = result.errorCode
			}
		}
		if err := a.Store.FinishJobSource(ctx, job.ID, result.sourceID, result.status, result.httpStatus, result.errorCode, result.itemCount, time.Now().UnixMilli()); err != nil && !errors.Is(err, storage.ErrNotFound) {
			a.Logger.Printf("job %s: finish source: %v", job.ID, err)
		}
	}
	if stale {
		a.interrupt(job)
		return
	}

	now := time.Now().UnixMilli()
	nextFetch := now + int64(details.IntervalMinutes)*60000
	if succeeded == 0 {
		if err := a.Store.FinishJob(ctx, job.ID, job.FeedID, "failed", 0, failed, lastError, now, nextFetch); err != nil {
			a.Logger.Printf("job %s: finish failed: %v", job.ID, err)
		}
		return
	}

	items, err := a.Store.LoadMergeItems(ctx, job.FeedID)
	if err != nil {
		a.Logger.Printf("job %s: load items: %v", job.ID, err)
		_ = a.Store.FinishJob(ctx, job.ID, job.FeedID, "failed", succeeded, failed, "internal_error", now, nextFetch)
		return
	}
	candidates := make([]feed.MergeCandidate, 0, len(items))
	for _, item := range items {
		sourceTitle := item.SourceTitle
		if sourceTitle == "" {
			sourceTitle = feed.HostFromURL(item.SourceURL)
		}
		candidates = append(candidates, feed.MergeCandidate{
			Item: feed.Item{
				GUID: item.GUID, Link: item.Link, Title: item.Title, SummaryHTML: item.SummaryHTML,
				PublishedAt: item.PublishedAt, EnclosureURL: item.EnclosureURL, EnclosureType: item.EnclosureType,
				EnclosureLength: item.EnclosureLength, Podcast: item.Podcast, StableKey: item.IdentityKey,
			},
			SourcePosition: item.SourcePosition,
			SourceTitle:    sourceTitle,
			SourceURL:      feed.DisplaySourceURL(item.SourceURL),
		})
	}
	merged := feed.Merge(candidates, details.MaxItems)
	outputURL, err := a.OutputURL(details.Feed)
	if err != nil {
		a.Logger.Printf("job %s: output URL: %v", job.ID, err)
		_ = a.Store.FinishJob(ctx, job.ID, job.FeedID, "failed", succeeded, failed, "internal_error", now, nextFetch)
		return
	}
	rssXML, err := feed.BuildRSS(feed.RSSChannel{
		Title: details.Title, Description: details.Description, Link: a.PreviewURL(details.ID),
		SelfURL: outputURL, PublishedAt: now, Items: merged,
	})
	if err != nil {
		a.Logger.Printf("job %s: render RSS: %v", job.ID, err)
		_ = a.Store.FinishJob(ctx, job.ID, job.FeedID, "failed", succeeded, failed, "internal_error", now, nextFetch)
		return
	}
	status := "partial"
	if failed == 0 {
		status = "succeeded"
	}
	sum := sha256.Sum256(rssXML)
	_, err = a.Store.Publish(ctx, storage.PublishParams{
		FeedID: job.FeedID, ConfigVersion: job.ConfigVersion, JobID: job.ID,
		RSSXML: string(rssXML), ContentHash: hex.EncodeToString(sum[:]), PublishedAt: now, NextFetchAt: nextFetch,
		Items: mergedItemsForSnapshot(merged), JobStatus: status, Succeeded: succeeded, Failed: failed, LastError: lastError,
	})
	if errors.Is(err, storage.ErrStaleVersion) {
		a.interrupt(job)
		return
	}
	if errors.Is(err, storage.ErrNotFound) {
		return
	}
	if err != nil {
		a.Logger.Printf("job %s: publish: %v", job.ID, err)
		_ = a.Store.FinishJob(ctx, job.ID, job.FeedID, "failed", succeeded, failed, "internal_error", now, nextFetch)
	}
}

func (a *App) fetchSource(ctx context.Context, f storage.Feed, job *storage.Job, source storage.Source) (result struct {
	sourceID   string
	status     string
	httpStatus int
	errorCode  string
	itemCount  int
	stale      bool
}) {
	result.sourceID = source.ID
	now := time.Now().UnixMilli()
	if err := a.Store.StartJobSource(ctx, job.ID, source.ID, now); err != nil {
		result.status = "failed"
		result.errorCode = "source_unreachable"
		return result
	}
	fetched, err := a.Fetcher.Fetch(ctx, source.URL, source.ETag, source.LastModified)
	if err != nil {
		code := fetcher.ErrCodeUnreachable
		var fetchErr *fetcher.Error
		if errors.As(err, &fetchErr) {
			code = fetchErr.Code
			result.httpStatus = fetchErr.HTTPStatus
		}
		_ = a.Store.UpdateSourceFailure(ctx, f.ID, source.ID, job.ConfigVersion, code, now)
		result.status, result.errorCode = "failed", code
		return result
	}
	if fetched.NotModified {
		if err := a.Store.UpdateSourceNotModified(ctx, f.ID, source.ID, job.ConfigVersion, now); err != nil {
			result.stale = true
			result.status = "interrupted"
			return result
		}
		result.status, result.httpStatus = "succeeded", 304
		return result
	}
	parsed, err := feed.Parse(fetched.Body, source.URL, now)
	if err != nil {
		code := fetcher.ClassifyParseError(err)
		_ = a.Store.UpdateSourceFailure(ctx, f.ID, source.ID, job.ConfigVersion, code, now)
		result.status, result.httpStatus, result.errorCode = "failed", fetched.Status, code
		return result
	}
	items := make([]storage.Item, 0, len(parsed.Items))
	for _, item := range parsed.Items {
		items = append(items, storage.Item{
			ID: uuid.NewString(), IdentityKey: item.StableKey, GUID: item.GUID, Link: item.Link,
			Title: item.Title, SummaryHTML: item.SummaryHTML, PublishedAt: item.PublishedAt,
			FirstSeenAt: now, EnclosureURL: item.EnclosureURL, EnclosureType: item.EnclosureType,
			EnclosureLength: item.EnclosureLength, Podcast: item.Podcast, PublishedExplicit: item.PublishedExplicit,
		})
	}
	cached, err := a.Store.CacheSourceResult(ctx, storage.CacheSourceParams{
		FeedID: f.ID, SourceID: source.ID, ConfigVersion: job.ConfigVersion,
		SourceTitle: parsed.Title, ETag: fetched.ETag, LastModified: fetched.LastModified,
		Items: items, MaxItems: f.MaxItems, Now: now,
	})
	if err != nil {
		if errors.Is(err, storage.ErrStaleVersion) || errors.Is(err, storage.ErrSourceGone) {
			result.stale = true
			result.status = "interrupted"
			return result
		}
		_ = a.Store.UpdateSourceFailure(ctx, f.ID, source.ID, job.ConfigVersion, "internal_error", now)
		result.status, result.errorCode = "failed", "internal_error"
		return result
	}
	result.status, result.httpStatus, result.itemCount = "succeeded", fetched.Status, cached
	return result
}

func (a *App) interrupt(job *storage.Job) {
	if err := a.Store.InterruptJobAndRequeue(a.ctx, job.ID, job.FeedID, "recovery", time.Now().UnixMilli()); err != nil && !errors.Is(err, storage.ErrNotFound) {
		a.Logger.Printf("job %s: interrupt and requeue: %v", job.ID, err)
	}
	a.Wake()
}

func mergedItemsForSnapshot(items []feed.OutputItem) []storage.Item {
	result := make([]storage.Item, 0, len(items))
	for _, item := range items {
		result = append(result, storage.Item{
			IdentityKey: item.GUID, Title: item.Title, SummaryHTML: item.SummaryHTML, Link: item.Link,
			PublishedAt: item.PublishedAt, SourceTitle: item.SourceTitle, SourceURL: item.SourceURL,
			EnclosureURL: item.EnclosureURL, EnclosureType: item.EnclosureType,
			EnclosureLength: item.EnclosureLength, Podcast: item.Podcast,
		})
	}
	return result
}
