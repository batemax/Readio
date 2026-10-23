package feed

import (
	"encoding/xml"
	"strings"
	"testing"
)

const rssSample = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd" xmlns:content="http://purl.org/rss/1.0/modules/content/">
  <channel>
    <title>Show &amp; Tell</title>
    <link>https://example.com/</link>
    <item>
      <title>Episode &amp; One</title>
      <link>/ep1</link>
      <guid isPermaLink="false">ep-1</guid>
      <description><![CDATA[<p>Hello <script>alert(1)</script><a href="javascript:alert(2)">x</a><img src="https://img.example/a.png" onerror="alert(1)"></p>]]></description>
      <pubDate>Mon, 02 Jan 2006 15:04:05 -0700</pubDate>
      <enclosure url="https://cdn.example/ep1.mp3" type="audio/mpeg" length="1234"/>
      <itunes:duration>01:02:03</itunes:duration>
      <itunes:explicit>yes</itunes:explicit>
      <itunes:author>Host</itunes:author>
      <itunes:image href="https://img.example/cover.jpg"/>
      <itunes:episode>7</itunes:episode>
      <itunes:season>2</itunes:season>
      <itunes:episodeType>full</itunes:episodeType>
    </item>
    <item>
      <title>No guid</title>
      <link>https://example.com/ep2</link>
      <content:encoded><![CDATA[<p>Second</p>]]></content:encoded>
      <pubDate>not a date</pubDate>
    </item>
  </channel>
</rss>`

func TestParseRSS(t *testing.T) {
	parsed, err := Parse([]byte(rssSample), "https://example.com/feed.xml", 1700000000000)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if parsed.Title != "Show & Tell" {
		t.Fatalf("title = %q", parsed.Title)
	}
	if len(parsed.Items) != 2 {
		t.Fatalf("items = %d", len(parsed.Items))
	}
	first := parsed.Items[0]
	if first.Title != "Episode & One" {
		t.Fatalf("title = %q", first.Title)
	}
	if first.Link != "https://example.com/ep1" {
		t.Fatalf("link = %q", first.Link)
	}
	if first.GUID != "ep-1" {
		t.Fatalf("guid = %q", first.GUID)
	}
	if !strings.Contains(first.SummaryHTML, "<p>Hello") {
		t.Fatalf("summary = %q", first.SummaryHTML)
	}
	for _, banned := range []string{"script", "javascript", "onerror"} {
		if strings.Contains(strings.ToLower(first.SummaryHTML), banned) {
			t.Fatalf("summary contains %q: %s", banned, first.SummaryHTML)
		}
	}
	if first.EnclosureURL != "https://cdn.example/ep1.mp3" || first.EnclosureLength != 1234 || first.EnclosureType != "audio/mpeg" {
		t.Fatalf("enclosure = %+v", first)
	}
	if first.Podcast["duration"] != "01:02:03" || first.Podcast["explicit"] != "true" ||
		first.Podcast["author"] != "Host" || first.Podcast["episode"] != "7" ||
		first.Podcast["season"] != "2" || first.Podcast["episodeType"] != "full" {
		t.Fatalf("podcast metadata = %+v", first.Podcast)
	}
	if first.PublishedAt != 1136239445000 {
		t.Fatalf("published = %d", first.PublishedAt)
	}
	second := parsed.Items[1]
	if second.PublishedAt != 1700000000000 || second.PublishedExplicit {
		t.Fatalf("fallback date = %d explicit=%v", second.PublishedAt, second.PublishedExplicit)
	}
	if second.StableKey == "" {
		t.Fatal("stable key missing")
	}
}

const atomSample = `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <title>Atom Show</title>
  <entry>
    <id>tag:example.com,2024:1</id>
    <title type="html">Hello &lt;b&gt;Atom&lt;/b&gt;</title>
    <link rel="alternate" href="/posts/1"/>
    <link rel="enclosure" href="https://cdn.example/1.mp3" type="audio/mpeg" length="99"/>
    <published>2024-05-01T10:00:00Z</published>
    <summary type="html">&lt;p&gt;Summary &lt;em&gt;here&lt;/em&gt;&lt;/p&gt;</summary>
  </entry>
  <entry>
    <id>tag:example.com,2024:2</id>
    <title type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml">XHTML <b>title</b></div></title>
    <link href="https://example.com/posts/2"/>
    <content type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml"><p>Body</p></div></content>
    <updated>2024-04-01T08:30:00+02:00</updated>
  </entry>
</feed>`

func TestParseAtom(t *testing.T) {
	parsed, err := Parse([]byte(atomSample), "https://example.com/atom.xml", 1700000000000)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if parsed.Title != "Atom Show" {
		t.Fatalf("title = %q", parsed.Title)
	}
	if len(parsed.Items) != 2 {
		t.Fatalf("items = %d", len(parsed.Items))
	}
	first := parsed.Items[0]
	if first.Title != "Hello Atom" {
		t.Fatalf("title = %q", first.Title)
	}
	if first.Link != "https://example.com/posts/1" {
		t.Fatalf("link = %q", first.Link)
	}
	if first.EnclosureURL != "https://cdn.example/1.mp3" || first.EnclosureLength != 99 {
		t.Fatalf("enclosure = %+v", first)
	}
	if first.PublishedAt != 1714557600000 {
		t.Fatalf("published = %d", first.PublishedAt)
	}
	second := parsed.Items[1]
	if !strings.Contains(second.Title, "XHTML") || !strings.Contains(second.Title, "title") {
		t.Fatalf("xhtml title = %q", second.Title)
	}
	if !strings.Contains(second.SummaryHTML, "<p>Body</p>") {
		t.Fatalf("xhtml content = %q", second.SummaryHTML)
	}
	if second.PublishedAt != 1711953000000 {
		t.Fatalf("updated = %d", second.PublishedAt)
	}
}

func TestParseErrors(t *testing.T) {
	if _, err := Parse([]byte("not xml"), "https://example.com/f", 1); err == nil {
		t.Fatal("expected error for non-XML")
	}
	if _, err := Parse([]byte(`<html><body>x</body></html>`), "https://example.com/f", 1); !isErr(err, ErrUnsupportedFormat) {
		t.Fatalf("expected unsupported, got %v", err)
	}
	if _, err := Parse([]byte(`<rss><channel><item><title>x</title></item></channel></rss>`), "https://example.com/f", 1); err != nil {
		t.Fatalf("minimal RSS should parse: %v", err)
	}
	if _, err := Parse([]byte(`<?xml version="1.0" encoding="ISO-8859-1"?><rss><channel></channel></rss>`), "https://example.com/f", 1); !isErr(err, ErrInvalidXML) {
		t.Fatalf("expected encoding rejection, got %v", err)
	}
}

func TestEmptyFeedIsValid(t *testing.T) {
	parsed, err := Parse([]byte(`<rss><channel><title>Empty</title></channel></rss>`), "https://example.com/f", 1)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(parsed.Items) != 0 {
		t.Fatalf("items = %d", len(parsed.Items))
	}
}

func TestMergeConflictAndOrder(t *testing.T) {
	guid := "same-guid"
	candidates := []MergeCandidate{
		{Item: Item{GUID: guid, Title: "old", PublishedAt: 1000, StableKey: "k1"}, SourcePosition: 0, SourceTitle: "A"},
		{Item: Item{GUID: guid, Title: "new", PublishedAt: 2000, StableKey: "k1"}, SourcePosition: 1, SourceTitle: "B"},
		{Item: Item{GUID: guid + "2", Title: "tie-first", PublishedAt: 2000, StableKey: "k2"}, SourcePosition: 0, SourceTitle: "A"},
		{Item: Item{GUID: guid + "3", Title: "tie-second", PublishedAt: 2000, StableKey: "k3"}, SourcePosition: 1, SourceTitle: "B"},
	}
	merged := Merge(candidates, 10)
	if len(merged) != 3 {
		t.Fatalf("merged = %d", len(merged))
	}
	byGUID := map[string]OutputItem{}
	for _, item := range merged {
		byGUID[item.GUID] = item
	}
	if byGUID["k1"].Title != "new" || byGUID["k1"].SourceTitle != "B" {
		t.Fatalf("newest conflict did not win: %+v", byGUID["k1"])
	}
	if merged[0].GUID != "k1" || merged[1].GUID != "k2" {
		t.Fatalf("unstable order: %v %v", merged[0].GUID, merged[1].GUID)
	}
	limited := Merge(candidates, 2)
	if len(limited) != 2 {
		t.Fatalf("limited = %d", len(limited))
	}
}

func TestBuildRSS(t *testing.T) {
	output, err := BuildRSS(RSSChannel{
		Title: "Merged & Feed", Description: "Desc", Link: "https://readio.example/feeds/1",
		SelfURL: "https://readio.example/rss/token.xml", PublishedAt: 1700000000000,
		Items: []OutputItem{{
			GUID: "abc", Title: "Ep <1>", Link: "https://example.com/1",
			SummaryHTML: `<p>Hello <b>world</b></p>`, PublishedAt: 1699999999000,
			EnclosureURL: "https://cdn.example/1.mp3", EnclosureType: "audio/mpeg", EnclosureLength: 12,
			Podcast: map[string]string{"duration": "10:00", "explicit": "false"}, SourceTitle: "A & B",
			SourceURL: "https://example.com/feed",
		}},
	})
	if err != nil {
		t.Fatalf("BuildRSS: %v", err)
	}
	var parsed struct {
		Channel struct {
			Title string `xml:"title"`
			Items []struct {
				Title string `xml:"title"`
				GUID  struct {
					Value       string `xml:",chardata"`
					IsPermaLink bool   `xml:"isPermaLink,attr"`
				} `xml:"guid"`
				Description string `xml:"description"`
			} `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.Unmarshal(output, &parsed); err != nil {
		t.Fatalf("output is not valid XML: %v\n%s", err, output)
	}
	if parsed.Channel.Title != "Merged & Feed" {
		t.Fatalf("channel title = %q", parsed.Channel.Title)
	}
	item := parsed.Channel.Items[0]
	if item.GUID.Value != "abc" || item.GUID.IsPermaLink {
		t.Fatalf("guid = %+v", item.GUID)
	}
	if item.Title != "Ep <1>" {
		t.Fatalf("title = %q", item.Title)
	}
	if !strings.Contains(item.Description, "<b>world</b>") || !strings.Contains(item.Description, "A &amp; B") {
		t.Fatalf("description = %q", item.Description)
	}
	if !strings.Contains(string(output), "isPermaLink=\"false\"") {
		t.Fatalf("missing isPermaLink=false:\n%s", output)
	}
}

func TestSanitizeAndText(t *testing.T) {
	sanitized := SanitizeHTML(`<div onclick="x"><script>bad()</script><p style="color:red">Hi <a href="javascript:bad()">link</a> <a href="/ok">ok</a><iframe src="x"></iframe><img src="data:image/png;base64,xx"></p></div>`, "https://example.com/base/")
	if strings.Contains(strings.ToLower(sanitized), "script") || strings.Contains(strings.ToLower(sanitized), "javascript") ||
		strings.Contains(strings.ToLower(sanitized), "onclick") || strings.Contains(strings.ToLower(sanitized), "iframe") ||
		strings.Contains(strings.ToLower(sanitized), "data:") || strings.Contains(strings.ToLower(sanitized), "style=") {
		t.Fatalf("unsafe sanitized output: %s", sanitized)
	}
	if !strings.Contains(sanitized, `href="https://example.com/ok"`) {
		t.Fatalf("relative link not resolved: %s", sanitized)
	}
	if text := HTMLToText("<p>Hello &amp; <b>world</b></p>"); text != "Hello & world" {
		t.Fatalf("text = %q", text)
	}
}

func TestParserLimits(t *testing.T) {
	var builder strings.Builder
	builder.WriteString(`<rss><channel>`)
	for i := 0; i < MaxItemsPerSource+1; i++ {
		builder.WriteString(`<item><title>x</title></item>`)
	}
	builder.WriteString(`</channel></rss>`)
	if _, err := Parse([]byte(builder.String()), "https://example.com/f", 1); !isErr(err, ErrTooManyItems) {
		t.Fatalf("expected too many items, got %v", err)
	}
}

func TestParseDate(t *testing.T) {
	cases := map[string]int64{
		"Mon, 02 Jan 2006 15:04:05 -0700": 1136239445000,
		"Mon, 02 Jan 2006 15:04:05 MST":   1136239445000,
		"2006-01-02T15:04:05Z":            1136214245000,
		"2006-01-02":                      1136160000000,
	}
	for input, want := range cases {
		got, ok := ParseDate(input)
		if !ok || got != want {
			t.Errorf("ParseDate(%q) = %d,%v want %d", input, got, ok, want)
		}
	}
	if _, ok := ParseDate("garbage"); ok {
		t.Fatal("garbage date accepted")
	}
}

func isErr(err error, target error) bool {
	for err != nil {
		if err == target {
			return true
		}
		type unwrapper interface{ Unwrap() error }
		unwrapped, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = unwrapped.Unwrap()
	}
	return false
}
