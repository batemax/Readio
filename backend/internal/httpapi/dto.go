package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	"readio/backend/internal/feed"
	"readio/backend/internal/storage"
)

type sourceDTO struct {
	ID            string  `json:"id"`
	URL           string  `json:"url"`
	Position      int     `json:"position"`
	Title         string  `json:"title"`
	Status        string  `json:"status"`
	LastAttemptAt *string `json:"last_attempt_at"`
	LastSuccessAt *string `json:"last_success_at"`
	LastErrorCode string  `json:"last_error_code,omitempty"`
}

type feedDTO struct {
	ID                     string      `json:"id"`
	Title                  string      `json:"title"`
	Description            string      `json:"description"`
	IntervalMinutes        int         `json:"interval_minutes"`
	MaxItems               int         `json:"max_items"`
	ConfigVersion          int64       `json:"config_version"`
	CreatedAt              string      `json:"created_at"`
	UpdatedAt              string      `json:"updated_at"`
	NextFetchAt            string      `json:"next_fetch_at"`
	LastPublishedAt        *string     `json:"last_published_at"`
	OutputURL              string      `json:"output_url"`
	SnapshotReady          bool        `json:"snapshot_ready"`
	SnapshotGeneration     int64       `json:"snapshot_generation"`
	ItemCount              int         `json:"item_count"`
	PublishedConfigVersion int64       `json:"published_config_version"`
	ActiveJob              *jobDTO     `json:"active_job"`
	Sources                []sourceDTO `json:"sources"`
	LastJobStatus          string      `json:"last_job_status,omitempty"`
}

type feedSummaryDTO struct {
	ID                     string  `json:"id"`
	Title                  string  `json:"title"`
	Description            string  `json:"description"`
	IntervalMinutes        int     `json:"interval_minutes"`
	MaxItems               int     `json:"max_items"`
	ConfigVersion          int64   `json:"config_version"`
	CreatedAt              string  `json:"created_at"`
	UpdatedAt              string  `json:"updated_at"`
	NextFetchAt            string  `json:"next_fetch_at"`
	LastPublishedAt        *string `json:"last_published_at"`
	OutputURL              string  `json:"output_url"`
	SnapshotReady          bool    `json:"snapshot_ready"`
	SnapshotGeneration     int64   `json:"snapshot_generation"`
	ItemCount              int     `json:"item_count"`
	PublishedConfigVersion int64   `json:"published_config_version"`
	LastJobStatus          string  `json:"last_job_status,omitempty"`
}

type jobSourceDTO struct {
	SourceID   string  `json:"source_id"`
	Status     string  `json:"status"`
	HTTPStatus *int    `json:"http_status"`
	ErrorCode  string  `json:"error_code,omitempty"`
	ItemCount  int     `json:"item_count"`
	StartedAt  *string `json:"started_at"`
	FinishedAt *string `json:"finished_at"`
}

type jobDTO struct {
	ID              string         `json:"id"`
	FeedID          string         `json:"feed_id"`
	ConfigVersion   int64          `json:"config_version"`
	Status          string         `json:"status"`
	TriggerKind     string         `json:"trigger_kind"`
	RequestedAt     string         `json:"requested_at"`
	StartedAt       *string        `json:"started_at"`
	FinishedAt      *string        `json:"finished_at"`
	SourceTotal     int            `json:"source_total"`
	SourceSucceeded int            `json:"source_succeeded"`
	SourceFailed    int            `json:"source_failed"`
	LastErrorCode   string         `json:"last_error_code,omitempty"`
	Sources         []jobSourceDTO `json:"sources,omitempty"`
}

type enclosureDTO struct {
	URL    string `json:"url"`
	Type   string `json:"type"`
	Length int64  `json:"length"`
}

type itemDTO struct {
	ID              string            `json:"id"`
	Title           string            `json:"title"`
	Link            string            `json:"link"`
	SummaryHTML     string            `json:"summary_html"`
	PublishedAt     string            `json:"published_at"`
	SourceTitle     string            `json:"source_title"`
	SourceURL       string            `json:"source_url"`
	Enclosure       *enclosureDTO     `json:"enclosure"`
	PodcastMetadata map[string]string `json:"podcast_metadata"`
}

func sourceToDTO(source storage.Source) sourceDTO {
	return sourceDTO{
		ID: source.ID, URL: source.URL, Position: source.Position, Title: source.Title, Status: source.Status,
		LastAttemptAt: formatTimePtr(source.LastAttemptAt), LastSuccessAt: formatTimePtr(source.LastSuccessAt),
		LastErrorCode: source.LastErrorCode,
	}
}

func jobToDTO(job *storage.Job) *jobDTO {
	if job == nil {
		return nil
	}
	dto := &jobDTO{
		ID: job.ID, FeedID: job.FeedID, ConfigVersion: job.ConfigVersion, Status: job.Status,
		TriggerKind: job.TriggerKind, RequestedAt: formatTime(job.RequestedAt),
		StartedAt: formatTimePtr(job.StartedAt), FinishedAt: formatTimePtr(job.FinishedAt),
		SourceTotal: job.SourceTotal, SourceSucceeded: job.SourceSucceeded, SourceFailed: job.SourceFailed,
		LastErrorCode: job.LastErrorCode,
	}
	for _, source := range job.Sources {
		var httpStatus *int
		if source.HTTPStatus != 0 {
			value := source.HTTPStatus
			httpStatus = &value
		}
		dto.Sources = append(dto.Sources, jobSourceDTO{
			SourceID: source.SourceID, Status: source.Status, HTTPStatus: httpStatus,
			ErrorCode: source.ErrorCode, ItemCount: source.ItemCount,
			StartedAt: formatTimePtr(source.StartedAt), FinishedAt: formatTimePtr(source.FinishedAt),
		})
	}
	return dto
}

func feedToDTO(details *storage.FeedDetails, outputURL string) feedDTO {
	var generation int64
	var itemCount int
	if details.Snapshot != nil {
		generation = details.Snapshot.Generation
		itemCount = details.Snapshot.ItemCount
	}
	dto := feedDTO{
		ID: details.ID, Title: details.Title, Description: details.Description,
		IntervalMinutes: details.IntervalMinutes, MaxItems: details.MaxItems, ConfigVersion: details.ConfigVersion,
		CreatedAt: formatTime(details.CreatedAt), UpdatedAt: formatTime(details.UpdatedAt),
		NextFetchAt: formatTime(details.NextFetchAt), LastPublishedAt: formatTimePtr(details.LastPublishedAt),
		OutputURL: outputURL, SnapshotReady: details.Snapshot != nil,
		SnapshotGeneration: generation, ItemCount: itemCount,
		PublishedConfigVersion: details.PublishedConfigVersion,
		ActiveJob:              jobToDTO(details.ActiveJob),
		LastJobStatus:          details.LastJobStatus,
	}
	for _, source := range details.Sources {
		dto.Sources = append(dto.Sources, sourceToDTO(source))
	}
	return dto
}

func summaryToDTO(summary storage.FeedSummary, outputURL string) feedSummaryDTO {
	return feedSummaryDTO{
		ID: summary.ID, Title: summary.Title, Description: summary.Description,
		IntervalMinutes: summary.IntervalMinutes, MaxItems: summary.MaxItems, ConfigVersion: summary.ConfigVersion,
		CreatedAt: formatTime(summary.CreatedAt), UpdatedAt: formatTime(summary.UpdatedAt),
		NextFetchAt: formatTime(summary.NextFetchAt), LastPublishedAt: formatTimePtr(summary.LastPublishedAt),
		OutputURL: outputURL, SnapshotReady: summary.SnapshotReady,
		SnapshotGeneration: summary.SnapshotGeneration, ItemCount: summary.ItemCount,
		PublishedConfigVersion: summary.PublishedConfigVersion,
		LastJobStatus:          summary.LastJobStatus,
	}
}

func itemToDTO(item storage.Item) itemDTO {
	dto := itemDTO{
		ID: item.IdentityKey, Title: item.Title, Link: item.Link, SummaryHTML: item.SummaryHTML,
		PublishedAt: formatTime(item.PublishedAt), SourceTitle: item.SourceTitle,
		SourceURL: feed.DisplaySourceURL(item.SourceURL), PodcastMetadata: item.Podcast,
	}
	if dto.PodcastMetadata == nil {
		dto.PodcastMetadata = map[string]string{}
	}
	if item.EnclosureURL != "" {
		dto.Enclosure = &enclosureDTO{URL: item.EnclosureURL, Type: item.EnclosureType, Length: item.EnclosureLength}
	}
	return dto
}

type listResponse[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"next_cursor"`
}

type itemsResponse struct {
	Items         []itemDTO `json:"items"`
	NextCursor    *string   `json:"next_cursor"`
	SnapshotReady bool      `json:"snapshot_ready"`
	Generation    int64     `json:"generation"`
}

type feedCursorPayload struct {
	CreatedAt int64  `json:"c"`
	ID        string `json:"i"`
}

type itemCursorPayload struct {
	Generation int64 `json:"g"`
	Position   int   `json:"p"`
}

func encodeCursor(payload any) string {
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeFeedCursor(raw string) (*storage.FeedCursor, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var payload feedCursorPayload
	if err := decodeCursor(raw, &payload); err != nil || payload.ID == "" {
		return nil, errors.New("invalid cursor")
	}
	return &storage.FeedCursor{CreatedAt: payload.CreatedAt, ID: payload.ID}, nil
}

func decodeItemCursor(raw string) (*itemCursorPayload, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var payload itemCursorPayload
	if err := decodeCursor(raw, &payload); err != nil || payload.Generation < 1 || payload.Position < 0 {
		return nil, errors.New("invalid cursor")
	}
	return &payload, nil
}

func decodeCursor(raw string, target any) error {
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(decoded, target)
}
