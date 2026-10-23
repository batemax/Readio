package storage

// Feed is a merge subscription configuration row.
type Feed struct {
	ID              string
	Title           string
	Description     string
	IntervalMinutes int
	MaxItems        int
	TokenHash       string
	TokenCiphertext string
	ConfigVersion   int64
	NextFetchAt     int64
	LastPublishedAt int64 // 0 means NULL
	CreatedAt       int64
	UpdatedAt       int64
}

// Source is a subscription source and its last fetch state.
type Source struct {
	ID            string
	FeedID        string
	URL           string
	URLHash       string
	Position      int
	Title         string
	Status        string
	LastAttemptAt int64 // 0 means NULL
	LastSuccessAt int64 // 0 means NULL
	LastErrorCode string
	ETag          string
	LastModified  string
	CreatedAt     int64
	UpdatedAt     int64
}

// Item is one cached or published feed entry.
type Item struct {
	ID                string
	IdentityKey       string
	GUID              string
	Link              string
	Title             string
	SummaryHTML       string
	PublishedAt       int64
	FirstSeenAt       int64
	EnclosureURL      string
	EnclosureType     string
	EnclosureLength   int64
	Podcast           map[string]string
	PublishedExplicit bool
	SourceTitle       string
	SourceURL         string
	SourcePosition    int
}

// Snapshot is the currently published RSS result.
type Snapshot struct {
	FeedID        string
	Generation    int64
	ConfigVersion int64
	RSSXML        string
	ContentHash   string
	ItemCount     int
	PublishedAt   int64
}

// Job is a refresh task.
type Job struct {
	ID              string
	FeedID          string
	ConfigVersion   int64
	Status          string
	TriggerKind     string
	RequestedAt     int64
	StartedAt       int64 // 0 means NULL
	FinishedAt      int64 // 0 means NULL
	SourceTotal     int
	SourceSucceeded int
	SourceFailed    int
	LastErrorCode   string
	Sources         []JobSource
}

// JobSource is a per-source execution record. source_id deliberately has no FK.
type JobSource struct {
	JobID      string
	SourceID   string
	Status     string
	HTTPStatus int
	ErrorCode  string
	ItemCount  int
	StartedAt  int64
	FinishedAt int64
}

// FeedDetails is the aggregate returned by the management API.
type FeedDetails struct {
	Feed
	Sources                []Source
	ActiveJob              *Job
	Snapshot               *Snapshot
	PublishedConfigVersion int64
	LastJobStatus          string
}

type FeedSummary struct {
	Feed
	LastJobStatus          string
	SnapshotReady          bool
	SnapshotGeneration     int64
	PublishedAt            int64
	ItemCount              int
	PublishedConfigVersion int64
}

type CreateFeedParams struct {
	ID              string
	Title           string
	Description     string
	IntervalMinutes int
	MaxItems        int
	TokenHash       string
	TokenCiphertext string
	Now             int64
	Sources         []CreateSourceParams
	JobID           string
}

type CreateSourceParams struct {
	ID      string
	URL     string
	URLHash string
}

type UpdateFeedParams struct {
	ID              string
	ConfigVersion   int64
	Title           string
	Description     string
	IntervalMinutes int
	MaxItems        int
	Now             int64
	JobID           string
	Sources         []UpdateSourceParams
}

type UpdateSourceParams struct {
	ID      string // empty for a new source
	URL     string
	URLHash string
}

type PublishParams struct {
	FeedID        string
	ConfigVersion int64
	JobID         string
	RSSXML        string
	ContentHash   string
	PublishedAt   int64
	NextFetchAt   int64
	Items         []Item
	JobStatus     string
	Succeeded     int
	Failed        int
	LastError     string
}

type SnapshotPage struct {
	Generation int64
	Items      []Item
	NextCursor int
	HasMore    bool
}
