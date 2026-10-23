package feed

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

type rssDocument struct {
	XMLName xml.Name   `xml:"rss"`
	Channel rssChannel `xml:"channel"`
}

type rssChannel struct {
	Title string    `xml:"title"`
	Link  string    `xml:"link"`
	Items []rssItem `xml:"item"`
}

type rssGUID struct {
	Value       string `xml:",chardata"`
	IsPermaLink string `xml:"isPermaLink,attr"`
}

type xmlImage struct {
	Href string `xml:"href,attr"`
	URL  string `xml:"url"`
}

type rssItem struct {
	Title       string       `xml:"title"`
	Link        string       `xml:"link"`
	GUID        rssGUID      `xml:"guid"`
	Description string       `xml:"description"`
	Encoded     string       `xml:"encoded"`
	PubDate     string       `xml:"pubDate"`
	Updated     string       `xml:"updated"`
	Enclosure   rssEnclosure `xml:"enclosure"`
	Duration    string       `xml:"duration"`
	Explicit    string       `xml:"explicit"`
	Author      string       `xml:"author"`
	Image       xmlImage     `xml:"image"`
	Episode     string       `xml:"episode"`
	Season      string       `xml:"season"`
	EpisodeType string       `xml:"episodeType"`
}

type rssEnclosure struct {
	URL    string `xml:"url,attr"`
	Type   string `xml:"type,attr"`
	Length string `xml:"length,attr"`
}

type atomDocument struct {
	XMLName xml.Name    `xml:"feed"`
	Title   atomText    `xml:"title"`
	Links   []atomLink  `xml:"link"`
	Entries []atomEntry `xml:"entry"`
}

type atomText struct {
	Type  string `xml:"type,attr"`
	Body  string `xml:",chardata"`
	Inner string `xml:",innerxml"`
}

type atomLink struct {
	Rel    string `xml:"rel,attr"`
	Href   string `xml:"href,attr"`
	Type   string `xml:"type,attr"`
	Length string `xml:"length,attr"`
}

type atomEntry struct {
	ID        string     `xml:"id"`
	Title     atomText   `xml:"title"`
	Links     []atomLink `xml:"link"`
	Summary   atomText   `xml:"summary"`
	Content   atomText   `xml:"content"`
	Published string     `xml:"published"`
	Updated   string     `xml:"updated"`
}

// Parse normalizes a single RSS 2.0 or Atom 1.0 document. fetchedAt is used as
// the stable fallback publication time when an entry has no valid date.
func Parse(data []byte, feedURL string, fetchedAt int64) (ParsedSource, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return ParsedSource{}, ErrInvalidXML
	}
	root, err := sniffRoot(data)
	if err != nil {
		return ParsedSource{}, err
	}
	switch root {
	case "rss":
		var doc rssDocument
		if err := decodeXML(data, &doc); err != nil {
			return ParsedSource{}, err
		}
		return parseRSS(doc, feedURL, fetchedAt)
	case "feed":
		var doc atomDocument
		if err := decodeXML(data, &doc); err != nil {
			return ParsedSource{}, err
		}
		return parseAtom(doc, feedURL, fetchedAt)
	default:
		return ParsedSource{}, ErrUnsupportedFormat
	}
}

func sniffRoot(data []byte) (string, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.Strict = true
	decoder.CharsetReader = charsetReader
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return "", ErrInvalidXML
		}
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrInvalidXML, err)
		}
		if start, ok := token.(xml.StartElement); ok {
			return strings.ToLower(start.Name.Local), nil
		}
	}
}

func charsetReader(charset string, input io.Reader) (io.Reader, error) {
	switch strings.ToLower(strings.TrimSpace(charset)) {
	case "utf-8", "utf8":
		return input, nil
	default:
		return nil, fmt.Errorf("%w: unsupported encoding %q", ErrInvalidXML, charset)
	}
}

func decodeXML(data []byte, target any) error {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.Strict = true
	decoder.CharsetReader = charsetReader
	if err := decoder.Decode(target); err != nil {
		if errors.Is(err, ErrInvalidXML) || errors.Is(err, ErrUnsupportedFormat) {
			return err
		}
		return fmt.Errorf("%w: %v", ErrInvalidXML, err)
	}
	return nil
}

func parseRSS(doc rssDocument, feedURL string, fetchedAt int64) (ParsedSource, error) {
	if len(doc.Channel.Items) > MaxItemsPerSource {
		return ParsedSource{}, ErrTooManyItems
	}
	result := ParsedSource{Title: NormalizeTitle(doc.Channel.Title)}
	for _, raw := range doc.Channel.Items {
		item := Item{
			GUID:  LimitString(strings.TrimSpace(raw.GUID.Value), 4096),
			Title: NormalizeTitle(raw.Title),
			Podcast: PodcastMetadata(map[string]string{
				"duration":    raw.Duration,
				"explicit":    raw.Explicit,
				"author":      raw.Author,
				"image":       firstNonEmpty(raw.Image.Href, raw.Image.URL),
				"episode":     raw.Episode,
				"season":      raw.Season,
				"episodeType": raw.EpisodeType,
			}),
		}
		if link, err := NormalizeURL(raw.Link, feedURL); err == nil {
			item.Link = link
		}
		summary := raw.Encoded
		if strings.TrimSpace(summary) == "" {
			summary = raw.Description
		}
		base := item.Link
		if base == "" {
			base = feedURL
		}
		item.SummaryHTML = SanitizeHTML(summary, base)
		if ms, ok := ParseDate(raw.PubDate); ok {
			item.PublishedAt, item.PublishedExplicit = ms, true
		} else if ms, ok := ParseDate(raw.Updated); ok {
			item.PublishedAt, item.PublishedExplicit = ms, true
		} else {
			item.PublishedAt = fetchedAt
		}
		enclosure := normalizeEnclosure(raw.Enclosure.URL, raw.Enclosure.Type, raw.Enclosure.Length)
		item.EnclosureURL, item.EnclosureType, item.EnclosureLength = enclosure.URL, enclosure.Type, enclosure.Length
		if item.Title == "" && item.Link == "" && item.GUID == "" && item.SummaryHTML == "" && item.EnclosureURL == "" {
			continue
		}
		item.StableKey = IdentityKey(item.GUID, item.Link, item.Title, item.EnclosureURL, item.PublishedAt, item.PublishedExplicit)
		result.Items = append(result.Items, item)
	}
	return result, nil
}

func parseAtom(doc atomDocument, feedURL string, fetchedAt int64) (ParsedSource, error) {
	if len(doc.Entries) > MaxItemsPerSource {
		return ParsedSource{}, ErrTooManyItems
	}
	result := ParsedSource{Title: NormalizeTitle(atomTextValue(doc.Title))}
	for _, raw := range doc.Entries {
		item := Item{
			GUID:    LimitString(strings.TrimSpace(raw.ID), 4096),
			Title:   NormalizeTitle(atomTextValue(raw.Title)),
			Podcast: map[string]string{},
		}
		var enclosure atomLink
		var hasEnclosure bool
		for _, link := range raw.Links {
			rel := strings.ToLower(strings.TrimSpace(link.Rel))
			switch {
			case rel == "enclosure" && !hasEnclosure:
				enclosure, hasEnclosure = link, true
			case (rel == "" || rel == "alternate") && item.Link == "":
				if normalized, err := NormalizeURL(link.Href, feedURL); err == nil {
					item.Link = normalized
				}
			}
		}
		if !hasEnclosure {
			for _, link := range raw.Links {
				if strings.EqualFold(link.Type, "audio/mpeg") || strings.HasPrefix(strings.ToLower(link.Type), "audio/") {
					enclosure, hasEnclosure = link, true
					break
				}
			}
		}
		if hasEnclosure {
			normalized := normalizeEnclosure(enclosure.Href, enclosure.Type, enclosure.Length)
			item.EnclosureURL, item.EnclosureType, item.EnclosureLength = normalized.URL, normalized.Type, normalized.Length
		}
		summary := ""
		if strings.TrimSpace(raw.Content.Body) != "" || strings.TrimSpace(raw.Content.Inner) != "" {
			summary = atomTextValue(raw.Content)
			if strings.EqualFold(raw.Content.Type, "text") {
				summary = htmlEscapeText(summary)
			}
		} else if strings.TrimSpace(raw.Summary.Body) != "" || strings.TrimSpace(raw.Summary.Inner) != "" {
			summary = atomTextValue(raw.Summary)
			if strings.EqualFold(raw.Summary.Type, "text") {
				summary = htmlEscapeText(summary)
			}
		}
		base := item.Link
		if base == "" {
			base = feedURL
		}
		item.SummaryHTML = SanitizeHTML(summary, base)
		if ms, ok := ParseDate(raw.Published); ok {
			item.PublishedAt, item.PublishedExplicit = ms, true
		} else if ms, ok := ParseDate(raw.Updated); ok {
			item.PublishedAt, item.PublishedExplicit = ms, true
		} else {
			item.PublishedAt = fetchedAt
		}
		if item.Title == "" && item.Link == "" && item.GUID == "" && item.SummaryHTML == "" && item.EnclosureURL == "" {
			continue
		}
		item.StableKey = IdentityKey(item.GUID, item.Link, item.Title, item.EnclosureURL, item.PublishedAt, item.PublishedExplicit)
		result.Items = append(result.Items, item)
	}
	return result, nil
}

type normalizedEnclosure struct {
	URL    string
	Type   string
	Length int64
}

func normalizeEnclosure(rawURL, rawType, rawLength string) normalizedEnclosure {
	normalized, err := NormalizeURL(rawURL, "")
	if err != nil {
		return normalizedEnclosure{}
	}
	mediaType := strings.TrimSpace(rawType)
	if mediaType == "" {
		mediaType = "audio/mpeg"
	}
	length, err := strconv.ParseInt(strings.TrimSpace(rawLength), 10, 64)
	if err != nil || length < 0 {
		length = 0
	}
	return normalizedEnclosure{URL: normalized, Type: LimitString(mediaType, 200), Length: length}
}

func atomTextValue(value atomText) string {
	if strings.EqualFold(value.Type, "xhtml") && strings.TrimSpace(value.Inner) != "" {
		return value.Inner
	}
	if strings.TrimSpace(value.Body) != "" {
		return value.Body
	}
	return value.Inner
}

func htmlEscapeText(value string) string {
	replacer := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return replacer.Replace(value)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
