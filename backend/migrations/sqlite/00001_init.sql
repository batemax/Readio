-- +goose Up
CREATE TABLE merge_feeds (
    id TEXT PRIMARY KEY,
    title TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 120),
    description TEXT NOT NULL DEFAULT '' CHECK (length(description) <= 2000),
    interval_minutes INTEGER NOT NULL DEFAULT 30 CHECK (interval_minutes BETWEEN 5 AND 10080),
    max_items INTEGER NOT NULL DEFAULT 500 CHECK (max_items BETWEEN 1 AND 5000),
    token_hash TEXT NOT NULL UNIQUE CHECK (length(token_hash) = 64),
    token_ciphertext TEXT NOT NULL,
    config_version INTEGER NOT NULL DEFAULT 1 CHECK (config_version >= 1),
    next_fetch_at INTEGER NOT NULL CHECK (next_fetch_at >= 0),
    last_published_at INTEGER CHECK (last_published_at IS NULL OR last_published_at >= 0),
    created_at INTEGER NOT NULL CHECK (created_at >= 0),
    updated_at INTEGER NOT NULL CHECK (updated_at >= 0)
);
CREATE INDEX merge_feeds_next_fetch_at_idx ON merge_feeds (next_fetch_at);
CREATE INDEX merge_feeds_created_at_idx ON merge_feeds (created_at, id);

CREATE TABLE sources (
    id TEXT PRIMARY KEY,
    feed_id TEXT NOT NULL REFERENCES merge_feeds (id) ON DELETE CASCADE,
    url TEXT NOT NULL CHECK (length(url) BETWEEN 1 AND 4096),
    url_hash TEXT NOT NULL CHECK (length(url_hash) = 64),
    position INTEGER NOT NULL CHECK (position >= 0),
    title TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'ok', 'error')),
    last_attempt_at INTEGER CHECK (last_attempt_at IS NULL OR last_attempt_at >= 0),
    last_success_at INTEGER CHECK (last_success_at IS NULL OR last_success_at >= 0),
    last_error_code TEXT,
    etag TEXT,
    last_modified TEXT,
    created_at INTEGER NOT NULL CHECK (created_at >= 0),
    updated_at INTEGER NOT NULL CHECK (updated_at >= 0),
    UNIQUE (feed_id, url_hash)
);
CREATE INDEX sources_feed_position_idx ON sources (feed_id, position, id);

CREATE TABLE source_items (
    id TEXT PRIMARY KEY,
    source_id TEXT NOT NULL REFERENCES sources (id) ON DELETE CASCADE,
    identity_key TEXT NOT NULL CHECK (length(identity_key) = 64),
    guid TEXT,
    link TEXT,
    title TEXT NOT NULL DEFAULT '',
    summary_html TEXT NOT NULL DEFAULT '',
    published_at INTEGER NOT NULL CHECK (published_at >= 0),
    first_seen_at INTEGER NOT NULL CHECK (first_seen_at >= 0),
    enclosure_url TEXT,
    enclosure_type TEXT,
    enclosure_length INTEGER,
    podcast_metadata TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(podcast_metadata) AND json_type(podcast_metadata) = 'object'),
    updated_at INTEGER NOT NULL CHECK (updated_at >= 0),
    UNIQUE (source_id, identity_key),
    CHECK (
        (enclosure_url IS NULL AND enclosure_type IS NULL AND enclosure_length IS NULL)
        OR (enclosure_url IS NOT NULL AND enclosure_type IS NOT NULL AND enclosure_length IS NOT NULL AND enclosure_length >= 0)
    )
);
CREATE INDEX source_items_source_published_idx ON source_items (source_id, published_at DESC, identity_key);

CREATE TABLE feed_snapshots (
    feed_id TEXT PRIMARY KEY REFERENCES merge_feeds (id) ON DELETE CASCADE,
    generation INTEGER NOT NULL CHECK (generation >= 1),
    config_version INTEGER NOT NULL CHECK (config_version >= 1),
    rss_xml TEXT NOT NULL,
    content_hash TEXT NOT NULL CHECK (length(content_hash) = 64),
    item_count INTEGER NOT NULL CHECK (item_count BETWEEN 0 AND 5000),
    published_at INTEGER NOT NULL CHECK (published_at >= 0)
);

CREATE TABLE feed_snapshot_items (
    feed_id TEXT NOT NULL REFERENCES feed_snapshots (feed_id) ON DELETE CASCADE,
    position INTEGER NOT NULL CHECK (position >= 0),
    identity_key TEXT NOT NULL CHECK (length(identity_key) = 64),
    title TEXT NOT NULL,
    summary_html TEXT NOT NULL,
    link TEXT,
    published_at INTEGER NOT NULL CHECK (published_at >= 0),
    source_title TEXT NOT NULL,
    source_url TEXT NOT NULL,
    enclosure_url TEXT,
    enclosure_type TEXT,
    enclosure_length INTEGER,
    podcast_metadata TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(podcast_metadata) AND json_type(podcast_metadata) = 'object'),
    PRIMARY KEY (feed_id, position),
    UNIQUE (feed_id, identity_key),
    CHECK (
        (enclosure_url IS NULL AND enclosure_type IS NULL AND enclosure_length IS NULL)
        OR (enclosure_url IS NOT NULL AND enclosure_type IS NOT NULL AND enclosure_length IS NOT NULL AND enclosure_length >= 0)
    )
);

CREATE TABLE refresh_jobs (
    id TEXT PRIMARY KEY,
    feed_id TEXT NOT NULL REFERENCES merge_feeds (id) ON DELETE CASCADE,
    config_version INTEGER NOT NULL CHECK (config_version >= 1),
    status TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'succeeded', 'partial', 'failed', 'interrupted')),
    trigger_kind TEXT NOT NULL CHECK (trigger_kind IN ('create', 'config', 'manual', 'scheduled', 'recovery')),
    requested_at INTEGER NOT NULL CHECK (requested_at >= 0),
    started_at INTEGER CHECK (started_at IS NULL OR started_at >= 0),
    finished_at INTEGER CHECK (finished_at IS NULL OR finished_at >= 0),
    source_total INTEGER NOT NULL CHECK (source_total BETWEEN 1 AND 100),
    source_succeeded INTEGER NOT NULL DEFAULT 0 CHECK (source_succeeded >= 0),
    source_failed INTEGER NOT NULL DEFAULT 0 CHECK (source_failed >= 0),
    last_error_code TEXT,
    CHECK (source_succeeded + source_failed <= source_total)
);
CREATE INDEX refresh_jobs_feed_requested_idx ON refresh_jobs (feed_id, requested_at DESC, id);
CREATE INDEX refresh_jobs_status_idx ON refresh_jobs (status, requested_at);
CREATE UNIQUE INDEX refresh_jobs_active_idx ON refresh_jobs (feed_id) WHERE status IN ('queued', 'running');

CREATE TABLE refresh_job_sources (
    job_id TEXT NOT NULL REFERENCES refresh_jobs (id) ON DELETE CASCADE,
    source_id TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'running', 'succeeded', 'failed', 'interrupted')),
    http_status INTEGER CHECK (http_status IS NULL OR (http_status BETWEEN 100 AND 599)),
    error_code TEXT,
    item_count INTEGER NOT NULL DEFAULT 0 CHECK (item_count >= 0),
    started_at INTEGER CHECK (started_at IS NULL OR started_at >= 0),
    finished_at INTEGER CHECK (finished_at IS NULL OR finished_at >= 0),
    PRIMARY KEY (job_id, source_id)
);

CREATE TABLE sessions (
    token_hash TEXT PRIMARY KEY CHECK (length(token_hash) = 64),
    created_at INTEGER NOT NULL CHECK (created_at >= 0),
    expires_at INTEGER NOT NULL CHECK (expires_at > created_at)
);
CREATE INDEX sessions_expires_at_idx ON sessions (expires_at);

-- +goose Down
DROP TABLE sessions;
DROP TABLE refresh_job_sources;
DROP TABLE refresh_jobs;
DROP TABLE feed_snapshot_items;
DROP TABLE feed_snapshots;
DROP TABLE source_items;
DROP TABLE sources;
DROP TABLE merge_feeds;
