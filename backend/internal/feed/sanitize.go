package feed

import (
	"html"
	"net/url"
	"strings"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var allowedElements = map[string]bool{
	"p": true, "br": true, "hr": true, "strong": true, "b": true, "em": true, "i": true,
	"u": true, "s": true, "strike": true, "del": true, "ins": true, "blockquote": true,
	"ul": true, "ol": true, "li": true, "h1": true, "h2": true, "h3": true, "h4": true,
	"h5": true, "h6": true, "a": true, "img": true, "code": true, "pre": true, "span": true,
	"div": true, "small": true, "sup": true, "sub": true, "figure": true, "figcaption": true,
	"table": true, "thead": true, "tbody": true, "tfoot": true, "tr": true, "th": true, "td": true,
}

var dropWithContent = map[string]bool{
	"script": true, "style": true, "iframe": true, "object": true, "embed": true,
	"form": true, "input": true, "button": true, "textarea": true, "select": true,
	"svg": true, "math": true, "video": true, "audio": true, "noscript": true,
	"template": true, "link": true, "meta": true, "base": true, "title": true, "head": true,
}

const maxSummaryRunes = 200000

// SanitizeHTML keeps a small allow-list of formatting tags and strips scripts,
// event handlers, styles and dangerous URLs. Relative links are resolved
// against base so the output remains useful after merging.
func SanitizeHTML(input, base string) string {
	input = CleanXMLText(input)
	if strings.TrimSpace(input) == "" {
		return ""
	}
	context := &xhtml.Node{Type: xhtml.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := xhtml.ParseFragment(strings.NewReader(input), context)
	if err != nil {
		return html.EscapeString(input)
	}
	var builder strings.Builder
	for _, node := range nodes {
		if node.Type == xhtml.TextNode {
			_ = xhtml.Render(&builder, &xhtml.Node{Type: xhtml.TextNode, Data: node.Data})
			continue
		}
		if node.Type != xhtml.ElementNode {
			continue
		}
		if filtered := sanitizeNodeTree(node, base); filtered != nil {
			_ = xhtml.Render(&builder, filtered)
		} else if !dropWithContent[strings.ToLower(node.Data)] {
			wrapper := &xhtml.Node{Type: xhtml.ElementNode, Data: "div"}
			appendPromotedChildren(wrapper, node, base)
			for child := wrapper.FirstChild; child != nil; child = child.NextSibling {
				_ = xhtml.Render(&builder, child)
			}
		}
	}
	result := CleanXMLText(LimitString(builder.String(), maxSummaryRunes))
	return result
}

// sanitizeNodeTree rebuilds an allowed node including filtered children.
func sanitizeNodeTree(node *xhtml.Node, base string) *xhtml.Node {
	name := strings.ToLower(node.Data)
	if dropWithContent[name] {
		return nil
	}
	if !allowedElements[name] {
		return nil
	}
	clean := &xhtml.Node{Type: xhtml.ElementNode, Data: name, DataAtom: node.DataAtom}
	switch name {
	case "a":
		if href := nodeAttribute(node, "href"); href != "" {
			if safe, ok := safeLinkURL(href, base); ok {
				clean.Attr = append(clean.Attr, xhtml.Attribute{Key: "href", Val: safe})
				clean.Attr = append(clean.Attr, xhtml.Attribute{Key: "rel", Val: "noopener noreferrer"})
				clean.Attr = append(clean.Attr, xhtml.Attribute{Key: "target", Val: "_blank"})
			}
		}
	case "img":
		src := nodeAttribute(node, "src")
		safe, ok := safeMediaURL(src, base)
		if !ok {
			return nil
		}
		clean.Attr = append(clean.Attr, xhtml.Attribute{Key: "src", Val: safe})
		if alt := nodeAttribute(node, "alt"); alt != "" {
			clean.Attr = append(clean.Attr, xhtml.Attribute{Key: "alt", Val: LimitString(alt, 500)})
		}
		clean.Attr = append(clean.Attr, xhtml.Attribute{Key: "loading", Val: "lazy"})
		clean.Attr = append(clean.Attr, xhtml.Attribute{Key: "referrerpolicy", Val: "no-referrer"})
	}
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == xhtml.TextNode {
			clean.AppendChild(&xhtml.Node{Type: xhtml.TextNode, Data: child.Data})
			continue
		}
		if child.Type == xhtml.ElementNode {
			if filtered := sanitizeNodeTree(child, base); filtered != nil {
				clean.AppendChild(filtered)
			} else if !dropWithContent[strings.ToLower(child.Data)] {
				appendPromotedChildren(clean, child, base)
			}
		}
	}
	return clean
}

// appendPromotedChildren keeps the text of unknown-but-harmless markup such as
// <font> while discarding the element itself.
func appendPromotedChildren(dst, src *xhtml.Node, base string) {
	for child := src.FirstChild; child != nil; child = child.NextSibling {
		switch child.Type {
		case xhtml.TextNode:
			dst.AppendChild(&xhtml.Node{Type: xhtml.TextNode, Data: child.Data})
		case xhtml.ElementNode:
			if filtered := sanitizeNodeTree(child, base); filtered != nil {
				dst.AppendChild(filtered)
			} else if !dropWithContent[strings.ToLower(child.Data)] {
				appendPromotedChildren(dst, child, base)
			}
		}
	}
}

func nodeAttribute(node *xhtml.Node, key string) string {
	for _, attr := range node.Attr {
		if strings.EqualFold(attr.Key, key) {
			return strings.TrimSpace(attr.Val)
		}
	}
	return ""
}

func safeLinkURL(raw, base string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	if !parsed.IsAbs() && base != "" {
		baseURL, err := url.Parse(base)
		if err != nil {
			return "", false
		}
		parsed = baseURL.ResolveReference(parsed)
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
		if parsed.Host == "" || parsed.User != nil {
			return "", false
		}
		return parsed.String(), true
	case "mailto":
		if parsed.Opaque == "" || strings.ContainsAny(parsed.Opaque, "\r\n") {
			return "", false
		}
		return "mailto:" + parsed.Opaque, true
	default:
		return "", false
	}
}

func safeMediaURL(raw, base string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	if !parsed.IsAbs() && base != "" {
		baseURL, err := url.Parse(base)
		if err != nil {
			return "", false
		}
		parsed = baseURL.ResolveReference(parsed)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", false
	}
	if parsed.Host == "" || parsed.User != nil {
		return "", false
	}
	return parsed.String(), true
}

// HTMLToText extracts visible text without executing or trusting markup.
func HTMLToText(input string) string {
	if input == "" {
		return ""
	}
	tokenizer := xhtml.NewTokenizer(strings.NewReader(input))
	var builder strings.Builder
	for {
		switch tokenizer.Next() {
		case xhtml.TextToken:
			builder.Write(tokenizer.Text())
		case xhtml.ErrorToken:
			return builder.String()
		}
	}
}
