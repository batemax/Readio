package feed

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// NormalizeURL resolves relative references, lowercases the scheme and host,
// strips fragments and default ports, and preserves path case and query data.
func NormalizeURL(raw, base string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("empty URL")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if !parsed.IsAbs() {
		if base == "" {
			return "", fmt.Errorf("relative URL without base")
		}
		baseURL, err := url.Parse(base)
		if err != nil {
			return "", err
		}
		parsed = baseURL.ResolveReference(parsed)
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("unsupported scheme")
	}
	if parsed.User != nil {
		return "", fmt.Errorf("userinfo is not allowed")
	}
	if parsed.Host == "" {
		return "", fmt.Errorf("missing host")
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return "", fmt.Errorf("missing host")
	}
	port := parsed.Port()
	if (parsed.Scheme == "http" && port == "80") || (parsed.Scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		parsed.Host = host + ":" + port
	} else {
		parsed.Host = host
	}
	parsed.Fragment = ""
	parsed.RawFragment = ""
	if parsed.Path == "" {
		parsed.Path = "/"
	}
	return parsed.String(), nil
}

// DisplaySourceURL removes query parameters and fragments so secret feed URLs
// never leak into previews or logs.
func DisplaySourceURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return ""
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return ""
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	parsed.RawFragment = ""
	return parsed.Scheme + "://" + parsed.Host + parsed.Path
}

// HostFromURL returns a display host or an empty string.
func HostFromURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return parsed.Hostname()
}

// IdentityKey hashes a typed GUID, link or fallback tuple.
func IdentityKey(guid, link, title, enclosure string, publishedAt int64, explicit bool) string {
	var payload string
	switch {
	case strings.TrimSpace(guid) != "":
		payload = "guid:" + strings.TrimSpace(guid)
	case strings.TrimSpace(link) != "":
		payload = "link:" + strings.TrimSpace(link)
	default:
		published := ""
		if explicit {
			published = strconv.FormatInt(publishedAt, 10)
		}
		payload = "fallback:" + NormalizeTitle(title) + "\x00" + enclosure + "\x00" + published
	}
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

// CleanXMLText replaces invalid UTF-8 and removes code points XML 1.0 forbids.
func CleanXMLText(value string) string {
	value = strings.ToValidUTF8(value, "")
	value = strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return r
		case r < 0x20:
			return -1
		case r == utf8.RuneError:
			return -1
		case r >= 0xD800 && r <= 0xDFFF:
			return -1
		case r == 0xFFFE || r == 0xFFFF:
			return -1
		default:
			return r
		}
	}, value)
	return value
}

// NormalizeTitle strips markup and collapses whitespace for plain-text titles.
func NormalizeTitle(value string) string {
	text := HTMLToText(value)
	text = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, CleanXMLText(text))
	return strings.TrimSpace(text)
}

// LimitString truncates by runes without splitting UTF-8.
func LimitString(value string, max int) string {
	if max <= 0 || utf8.RuneCountInString(value) <= max {
		return value
	}
	runes := []rune(value)
	return string(runes[:max])
}

var podcastKeys = []string{"duration", "explicit", "author", "image", "episode", "season", "episodeType"}

// PodcastMetadata keeps only the supported podcast fields with valid values.
func PodcastMetadata(values map[string]string) map[string]string {
	result := make(map[string]string)
	for _, key := range podcastKeys {
		value := strings.TrimSpace(values[key])
		if value == "" {
			continue
		}
		switch key {
		case "duration":
			value = LimitString(value, 32)
		case "explicit":
			value = strings.ToLower(value)
			if value != "true" && value != "false" && value != "yes" && value != "no" && value != "clean" {
				continue
			}
			if value == "yes" {
				value = "true"
			}
			if value == "no" {
				value = "false"
			}
		case "author":
			value = LimitString(NormalizeTitle(value), 200)
		case "image":
			normalized, err := NormalizeURL(value, "")
			if err != nil {
				continue
			}
			value = normalized
		case "episode", "season":
			if _, err := strconv.Atoi(value); err != nil {
				continue
			}
		case "episodeType":
			value = strings.ToLower(LimitString(value, 32))
			if value != "full" && value != "trailer" && value != "bonus" {
				continue
			}
		}
		if value != "" {
			result[key] = value
		}
	}
	return result
}
