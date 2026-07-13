// Package markdown is a small, owned CommonMark-subset renderer — a Go port of
// the parser in satori-hateoas (src/nostr/markdown.ts), kept dependency-free on
// purpose. It handles headings, paragraphs, lists, blockquotes, fenced code,
// rules, and inline bold/italic/code/links/autolinks; unknown syntax degrades to
// plain text. Everything is HTML-escaped — the only raw tag honored is a bare
// <br>. Images are rendered as inert alt text (never an <img>), so a preview
// never fetches a remote host.
package markdown

import (
	"html"
	"regexp"
	"strings"
)

var (
	reHeading  = regexp.MustCompile(`^(#{1,6})\s+(.*)$`)
	reHR       = regexp.MustCompile(`^\s*(-{3,}|\*{3,}|_{3,})\s*$`)
	reBROnly   = regexp.MustCompile(`^\s*<[bB][rR]\s*/?>\s*$`)
	reList     = regexp.MustCompile(`^\s*([-*+]|\d+\.)\s+`)
	reOrdered  = regexp.MustCompile(`^\s*\d+\.\s+`)
	reFence    = regexp.MustCompile("^```(.*)$")
	reFenceEnd = regexp.MustCompile("^```")
	reQuote    = regexp.MustCompile(`^>\s?`)
	reSetext   = regexp.MustCompile(`^\s*(=+|-+)\s*$`)
	reImgOnly  = regexp.MustCompile(`^!\[([^\]]*)\]\(\s*([^)\s]+)(?:\s+"[^"]*")?\s*\)$`)

	// Inline groups: 1 code · 2 image · 3 link · 4 autolink · 5/6 strong · 7/8 em · 9 <br>.
	reInline = regexp.MustCompile(
		"(`[^`]+`)" +
			`|(!\[[^\]]*\]\(\s*[^)\s]+(?:\s+"[^"]*")?\s*\))` +
			`|(\[[^\]]+\]\(\s*[^)\s]+(?:\s+"[^"]*")?\s*\))` +
			`|(<https?://[^>\s]+>)` +
			`|(\*\*[^*]+\*\*)|(__[^_]+__)|(\*[^*]+\*)|(_[^_]+_)` +
			`|(<[bB][rR]\s*/?>)`)
	reLinkParts = regexp.MustCompile(`^\[([^\]]+)\]\(\s*([^)\s]+)(?:\s+"[^"]*")?\s*\)$`)
)

// ToHTML renders a Markdown document to safe, escaped HTML (no wrapper element).
func ToHTML(md string) string {
	var b strings.Builder
	for _, blk := range parseBlocks(md) {
		renderBlock(&b, blk)
	}
	return b.String()
}

type block struct {
	kind    string // heading|paragraph|list|quote|code|hr|break|image
	level   int
	ordered bool
	text    string
	items   []string
	url     string
	alt     string
}

func parseBlocks(md string) []block {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	var blocks []block
	i := 0
	for i < len(lines) {
		line := lines[i]
		if strings.TrimSpace(line) == "" {
			i++
			continue
		}
		if m := reFence.FindStringSubmatch(line); m != nil {
			var buf []string
			i++
			for i < len(lines) && !reFenceEnd.MatchString(lines[i]) {
				buf = append(buf, lines[i])
				i++
			}
			i++ // closing fence
			blocks = append(blocks, block{kind: "code", text: strings.Join(buf, "\n")})
			continue
		}
		if m := reHeading.FindStringSubmatch(line); m != nil {
			blocks = append(blocks, block{kind: "heading", level: len(m[1]), text: strings.TrimSpace(m[2])})
			i++
			continue
		}
		if reHR.MatchString(line) {
			blocks = append(blocks, block{kind: "hr"})
			i++
			continue
		}
		if reBROnly.MatchString(line) {
			blocks = append(blocks, block{kind: "break"})
			i++
			continue
		}
		if m := reImgOnly.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			blocks = append(blocks, block{kind: "image", alt: m[1], url: m[2]})
			i++
			continue
		}
		if reQuote.MatchString(line) {
			var buf []string
			for i < len(lines) && reQuote.MatchString(lines[i]) {
				buf = append(buf, reQuote.ReplaceAllString(lines[i], ""))
				i++
			}
			blocks = append(blocks, block{kind: "quote", text: strings.Join(buf, "\n")})
			continue
		}
		if reList.MatchString(line) {
			ordered := reOrdered.MatchString(line)
			var items []string
			for i < len(lines) && reList.MatchString(lines[i]) {
				items = append(items, reList.ReplaceAllString(lines[i], ""))
				i++
			}
			blocks = append(blocks, block{kind: "list", ordered: ordered, items: items})
			continue
		}
		// Setext heading: a text line underlined by only = (H1) or - (H2).
		if i+1 < len(lines) && reSetext.MatchString(lines[i+1]) {
			level := 2
			if strings.TrimSpace(lines[i+1])[0] == '=' {
				level = 1
			}
			blocks = append(blocks, block{kind: "heading", level: level, text: strings.TrimSpace(line)})
			i += 2
			continue
		}
		// Paragraph: gather until a blank line or the next block-starter.
		var buf []string
		for i < len(lines) {
			l := lines[i]
			if strings.TrimSpace(l) == "" || reFenceEnd.MatchString(l) || reHeading.MatchString(l) ||
				reQuote.MatchString(l) || reList.MatchString(l) || reHR.MatchString(l) {
				break
			}
			buf = append(buf, l)
			i++
		}
		blocks = append(blocks, block{kind: "paragraph", text: strings.Join(buf, "\n")})
	}
	return blocks
}

func renderBlock(b *strings.Builder, blk block) {
	switch blk.kind {
	case "heading":
		lvl := blk.level
		if lvl > 6 {
			lvl = 6
		}
		tag := "h" + string(rune('0'+lvl))
		b.WriteString("<" + tag + ">")
		renderInline(b, blk.text)
		b.WriteString("</" + tag + ">")
	case "paragraph":
		b.WriteString("<p>")
		renderInline(b, blk.text)
		b.WriteString("</p>")
	case "list":
		tag := "ul"
		if blk.ordered {
			tag = "ol"
		}
		b.WriteString("<" + tag + ">")
		for _, it := range blk.items {
			b.WriteString("<li>")
			renderInline(b, it)
			b.WriteString("</li>")
		}
		b.WriteString("</" + tag + ">")
	case "quote":
		b.WriteString("<blockquote>")
		renderInline(b, blk.text)
		b.WriteString("</blockquote>")
	case "code":
		b.WriteString(`<pre class="md-pre"><code>`)
		b.WriteString(html.EscapeString(blk.text))
		b.WriteString("</code></pre>")
	case "hr":
		b.WriteString("<hr>")
	case "break":
		b.WriteString("<br>")
	case "image":
		writeInertImage(b, blk.alt)
	}
}

func renderInline(b *strings.Builder, text string) {
	last := 0
	for _, m := range reInline.FindAllStringSubmatchIndex(text, -1) {
		start, end := m[0], m[1]
		if start > last {
			b.WriteString(html.EscapeString(text[last:start]))
		}
		tok := text[start:end]
		switch {
		case has(m, 1): // `code`
			b.WriteString("<code>")
			b.WriteString(html.EscapeString(tok[1 : len(tok)-1]))
			b.WriteString("</code>")
		case has(m, 2): // ![alt](url) → inert
			if mm := reImgOnly.FindStringSubmatch(tok); mm != nil {
				writeInertImage(b, mm[1])
			}
		case has(m, 3): // [text](href)
			if mm := reLinkParts.FindStringSubmatch(tok); mm != nil {
				writeLink(b, mm[1], mm[2])
			}
		case has(m, 4): // <url> autolink
			url := tok[1 : len(tok)-1]
			writeLink(b, url, url)
		case has(m, 5) || has(m, 6): // **strong** / __strong__
			b.WriteString("<strong>")
			b.WriteString(html.EscapeString(tok[2 : len(tok)-2]))
			b.WriteString("</strong>")
		case has(m, 9): // <br>
			b.WriteString("<br>")
		default: // *em* / _em_
			b.WriteString("<em>")
			b.WriteString(html.EscapeString(tok[1 : len(tok)-1]))
			b.WriteString("</em>")
		}
		last = end
	}
	if last < len(text) {
		b.WriteString(html.EscapeString(text[last:]))
	}
}

// has reports whether capture group n participated in a
// FindAllStringSubmatchIndex match.
func has(m []int, n int) bool {
	return 2*n+1 < len(m) && m[2*n] >= 0
}

// writeLink emits an anchor with a scheme-guarded href (only http/https/mailto/
// relative survive; anything else — javascript:, data: — degrades to plain text).
func writeLink(b *strings.Builder, text, href string) {
	if !safeHref(href) {
		b.WriteString(html.EscapeString(text))
		return
	}
	b.WriteString(`<a href="`)
	b.WriteString(html.EscapeString(href))
	b.WriteString(`" rel="noopener noreferrer">`)
	b.WriteString(html.EscapeString(text))
	b.WriteString("</a>")
}

// writeInertImage renders a Markdown image as a non-fetching label, so a preview
// never reaches out to a remote host.
func writeInertImage(b *strings.Builder, alt string) {
	label := strings.TrimSpace(alt)
	if label == "" {
		label = "image"
	}
	b.WriteString(`<span class="md-img">🖼 `)
	b.WriteString(html.EscapeString(label))
	b.WriteString("</span>")
}

// safeHref reports whether an href may be emitted as a link. Only http/https/
// mailto and scheme-relative URLs pass; anything else (javascript:, data:, …) is
// rejected. Leading/embedded C0 control bytes and whitespace are stripped before
// the scheme is read, because browsers ignore them when resolving a scheme — so
// "\x01\x02javascript:" must not slip past as a "relative" URL.
func safeHref(href string) bool {
	h := stripControl(href)
	if h == "" {
		return false
	}
	for i := 0; i < len(h); i++ {
		switch h[i] {
		case '/', '?', '#':
			return true // path/query/fragment before any ':' → relative, safe
		case ':':
			scheme := strings.ToLower(h[:i])
			return scheme == "http" || scheme == "https" || scheme == "mailto"
		}
	}
	return true // no scheme at all → relative
}

// stripControl removes ASCII whitespace and C0/DEL control bytes, matching how
// browsers sanitise a URL before scheme resolution.
func stripControl(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; c > 0x20 && c != 0x7f {
			b.WriteByte(c)
		}
	}
	return b.String()
}
