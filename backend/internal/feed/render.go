package feed

import (
	"encoding/xml"
	"fmt"
	"html"
	"strings"
	"time"
)

const itunesNamespace = "http://www.itunes.com/dtds/podcast-1.0.dtd"

type rssOutput struct {
	XMLName  xml.Name      `xml:"rss"`
	Version  string        `xml:"version,attr"`
	ITunesNS string        `xml:"xmlns:itunes,attr"`
	AtomNS   string        `xml:"xmlns:atom,attr,omitempty"`
	Channel  channelOutput `xml:"channel"`
}

type channelOutput struct {
	Title         string          `xml:"title"`
	Link          string          `xml:"link"`
	Description   string          `xml:"description"`
	Language      string          `xml:"language,omitempty"`
	LastBuildDate string          `xml:"lastBuildDate,omitempty"`
	Generator     string          `xml:"generator,omitempty"`
	AtomLink      *atomLinkOutput `xml:"atom:link,omitempty"`
	Items         []itemOutput    `xml:"item"`
}

type atomLinkOutput struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
}

type guidOutput struct {
	Value       string `xml:",chardata"`
	IsPermaLink bool   `xml:"isPermaLink,attr"`
}

type enclosureOutput struct {
	URL    string `xml:"url,attr"`
	Type   string `xml:"type,attr"`
	Length int64  `xml:"length,attr"`
}

type itunesImageOutput struct {
	Href string `xml:"href,attr"`
}

type itemOutput struct {
	Title       string             `xml:"title"`
	Link        string             `xml:"link,omitempty"`
	Description string             `xml:"description"`
	GUID        guidOutput         `xml:"guid"`
	PubDate     string             `xml:"pubDate"`
	Enclosure   *enclosureOutput   `xml:"enclosure,omitempty"`
	Duration    string             `xml:"itunes:duration,omitempty"`
	Explicit    string             `xml:"itunes:explicit,omitempty"`
	Author      string             `xml:"itunes:author,omitempty"`
	Image       *itunesImageOutput `xml:"itunes:image,omitempty"`
	Episode     string             `xml:"itunes:episode,omitempty"`
	Season      string             `xml:"itunes:season,omitempty"`
	EpisodeType string             `xml:"itunes:episodeType,omitempty"`
}

// BuildRSS renders a merged channel as RSS 2.0 with iTunes podcast fields.
func BuildRSS(channel RSSChannel) ([]byte, error) {
	if strings.TrimSpace(channel.Title) == "" {
		return nil, fmt.Errorf("channel title is required")
	}
	if channel.PublishedAt <= 0 {
		channel.PublishedAt = time.Now().UnixMilli()
	}
	language := strings.TrimSpace(channel.Language)
	if language == "" {
		language = "zh-cn"
	}
	output := rssOutput{
		Version:  "2.0",
		ITunesNS: itunesNamespace,
		Channel: channelOutput{
			Title:         CleanXMLText(channel.Title),
			Link:          CleanXMLText(channel.Link),
			Description:   CleanXMLText(channel.Description),
			Language:      language,
			Generator:     "Readio",
			LastBuildDate: formatRSSDate(channel.PublishedAt),
		},
	}
	if channel.SelfURL != "" {
		output.AtomNS = "http://www.w3.org/2005/Atom"
		output.Channel.AtomLink = &atomLinkOutput{Href: CleanXMLText(channel.SelfURL), Rel: "self", Type: "application/rss+xml"}
	}
	for _, item := range channel.Items {
		description := CleanXMLText(item.SummaryHTML)
		description = appendSource(description, item.SourceTitle, item.SourceURL)
		out := itemOutput{
			Title:       CleanXMLText(LimitString(item.Title, 2000)),
			Link:        CleanXMLText(item.Link),
			Description: description,
			GUID:        guidOutput{Value: item.GUID, IsPermaLink: false},
			PubDate:     formatRSSDate(item.PublishedAt),
		}
		if item.EnclosureURL != "" {
			enclosureType := item.EnclosureType
			if enclosureType == "" {
				enclosureType = "audio/mpeg"
			}
			out.Enclosure = &enclosureOutput{URL: item.EnclosureURL, Type: enclosureType, Length: item.EnclosureLength}
		}
		out.Duration = CleanXMLText(item.Podcast["duration"])
		out.Explicit = CleanXMLText(item.Podcast["explicit"])
		out.Author = CleanXMLText(item.Podcast["author"])
		if image := CleanXMLText(item.Podcast["image"]); image != "" {
			out.Image = &itunesImageOutput{Href: image}
		}
		out.Episode = CleanXMLText(item.Podcast["episode"])
		out.Season = CleanXMLText(item.Podcast["season"])
		out.EpisodeType = CleanXMLText(item.Podcast["episodeType"])
		output.Channel.Items = append(output.Channel.Items, out)
	}

	body, err := xml.MarshalIndent(output, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("render RSS: %w", err)
	}
	result := append([]byte(`<?xml version="1.0" encoding="UTF-8"?>`+"\n"), body...)
	result = append(result, '\n')
	return result, nil
}

func formatRSSDate(ms int64) string {
	if ms <= 0 {
		ms = time.Now().UnixMilli()
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC1123Z)
}

func appendSource(description, sourceTitle, sourceURL string) string {
	title := html.EscapeString(CleanXMLText(strings.TrimSpace(sourceTitle)))
	url := html.EscapeString(CleanXMLText(strings.TrimSpace(sourceURL)))
	switch {
	case title != "" && url != "":
		return description + fmt.Sprintf(`<p><small>来源：<a href="%s" rel="noopener noreferrer">%s</a></small></p>`, url, title)
	case title != "":
		return description + fmt.Sprintf(`<p><small>来源：%s</small></p>`, title)
	default:
		return description
	}
}
