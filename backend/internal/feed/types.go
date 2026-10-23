// Package feed parses RSS/Atom documents, normalizes entries and renders the
// merged RSS 2.0 output. It has no HTTP or storage dependencies.
package feed

import (
	"errors"
	"sort"
	"time"
)

var (
	ErrInvalidXML        = errors.New("invalid XML")
	ErrUnsupportedFormat = errors.New("unsupported feed format")
	ErrTooManyItems      = errors.New("too many items")
)

const MaxItemsPerSource = 10000

// ParsedSource is a normalized single-source feed document.
type ParsedSource struct {
	Title string
	Items []Item
}

// Item is one normalized source entry.
type Item struct {
	GUID              string
	Link              string
	Title             string
	SummaryHTML       string
	PublishedAt       int64
	PublishedExplicit bool
	EnclosureURL      string
	EnclosureType     string
	EnclosureLength   int64
	Podcast           map[string]string
	StableKey         string
}

// Key returns the item's stable deduplication key. GUIDs win, then normalized
// links, then a digest of title, enclosure and publication time.
func (i Item) Key() string {
	if i.StableKey != "" {
		return i.StableKey
	}
	return IdentityKey(i.GUID, i.Link, i.Title, i.EnclosureURL, i.PublishedAt, i.PublishedExplicit)
}

// MergeCandidate associates a cached item with its source order for conflict
// resolution.
type MergeCandidate struct {
	Item
	SourcePosition int
	SourceTitle    string
	SourceURL      string
}

// OutputItem is a merged entry ready for RSS rendering.
type OutputItem struct {
	GUID            string
	Title           string
	Link            string
	SummaryHTML     string
	PublishedAt     int64
	EnclosureURL    string
	EnclosureType   string
	EnclosureLength int64
	Podcast         map[string]string
	SourceTitle     string
	SourceURL       string
}

// RSSChannel describes the generated feed.
type RSSChannel struct {
	Title       string
	Description string
	Link        string
	SelfURL     string
	Language    string
	PublishedAt int64
	Items       []OutputItem
}

// Merge resolves duplicate identities and returns a stable newest-first list.
func Merge(candidates []MergeCandidate, maxItems int) []OutputItem {
	if maxItems < 1 {
		maxItems = 500
	}
	selected := make(map[string]MergeCandidate, len(candidates))
	for _, candidate := range candidates {
		key := candidate.Key()
		existing, ok := selected[key]
		if !ok || candidateWins(candidate, existing) {
			selected[key] = candidate
		}
	}
	result := make([]OutputItem, 0, len(selected))
	for key, candidate := range selected {
		result = append(result, OutputItem{
			GUID:            key,
			Title:           candidate.Title,
			Link:            candidate.Link,
			SummaryHTML:     candidate.SummaryHTML,
			PublishedAt:     candidate.PublishedAt,
			EnclosureURL:    candidate.EnclosureURL,
			EnclosureType:   candidate.EnclosureType,
			EnclosureLength: candidate.EnclosureLength,
			Podcast:         candidate.Podcast,
			SourceTitle:     candidate.SourceTitle,
			SourceURL:       candidate.SourceURL,
		})
	}
	sortOutputItems(result)
	if len(result) > maxItems {
		result = result[:maxItems]
	}
	return result
}

func candidateWins(candidate, current MergeCandidate) bool {
	if candidate.PublishedAt != current.PublishedAt {
		return candidate.PublishedAt > current.PublishedAt
	}
	if candidate.SourcePosition != current.SourcePosition {
		return candidate.SourcePosition < current.SourcePosition
	}
	return candidate.Key() < current.Key()
}

func sortOutputItems(items []OutputItem) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].PublishedAt != items[j].PublishedAt {
			return items[i].PublishedAt > items[j].PublishedAt
		}
		return items[i].GUID < items[j].GUID
	})
}

// TimeFromMillis converts stored Unix milliseconds to UTC time.
func TimeFromMillis(ms int64) time.Time {
	return time.UnixMilli(ms).UTC()
}
