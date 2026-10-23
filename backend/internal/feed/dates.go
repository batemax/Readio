package feed

import (
	"regexp"
	"strings"
	"time"
)

var dateLayouts = []string{
	time.RFC3339Nano,
	time.RFC3339,
	time.RFC1123Z,
	time.RFC1123,
	time.RFC822Z,
	time.RFC822,
	"Mon, 2 Jan 2006 15:04:05 -0700",
	"Mon, 2 Jan 2006 15:04:05 MST",
	"Mon, 02 Jan 2006 15:04 -0700",
	"Mon, 2 Jan 2006 15:04 MST",
	"2 Jan 2006 15:04:05 -0700",
	"2 Jan 2006 15:04:05 MST",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05 -0700",
	"2006-01-02 15:04:05",
	"2006-01-02",
	"Mon Jan _2 15:04:05 2006",
	"Mon Jan 2 15:04:05 2006",
}

var zoneOffsets = map[string]string{
	"UT": "+0000", "UTC": "+0000", "GMT": "+0000",
	"EST": "-0500", "EDT": "-0400", "CST": "-0600", "CDT": "-0500",
	"MST": "-0700", "MDT": "-0600", "PST": "-0800", "PDT": "-0700",
}

var trailingZone = regexp.MustCompile(`(?i)\b(UT|UTC|GMT|EST|EDT|CST|CDT|MST|MDT|PST|PDT)$`)

// ParseDate accepts the common RFC 822/1123/3339 variants found in feeds.
// Invalid or missing dates are reported as false.
func ParseDate(raw string) (int64, bool) {
	value := strings.TrimSpace(CleanXMLText(raw))
	if value == "" {
		return 0, false
	}
	if match := trailingZone.FindString(value); match != "" {
		value = strings.TrimSuffix(value, match) + zoneOffsets[strings.ToUpper(match)]
	}
	for _, layout := range dateLayouts {
		if parsed, err := time.Parse(layout, value); err == nil {
			ms := parsed.UTC().UnixMilli()
			if ms < 0 {
				return 0, false
			}
			return ms, true
		}
	}
	return 0, false
}
