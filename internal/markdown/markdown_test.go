package markdown

import (
	"strings"
	"testing"
)

func TestBlocks(t *testing.T) {
	cases := map[string]string{
		"# Title":        "<h1>Title</h1>",
		"## Sub":         "<h2>Sub</h2>",
		"plain para":     "<p>plain para</p>",
		"- a\n- b":       "<ul><li>a</li><li>b</li></ul>",
		"1. a\n2. b":     "<ol><li>a</li><li>b</li></ol>",
		"> quoted":       "<blockquote>quoted</blockquote>",
		"---":            "<hr>",
		"```\ncode\n```": "<pre class=\"md-pre\"><code>code</code></pre>",
		"Title\n=====":   "<h1>Title</h1>",
	}
	for in, want := range cases {
		if got := ToHTML(in); got != want {
			t.Errorf("ToHTML(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInline(t *testing.T) {
	cases := map[string]string{
		"**bold**":               "<p><strong>bold</strong></p>",
		"_em_":                   "<p><em>em</em></p>",
		"`x=1`":                  "<p><code>x=1</code></p>",
		"[t](https://a.example)": `<p><a href="https://a.example" rel="noopener noreferrer">t</a></p>`,
	}
	for in, want := range cases {
		if got := ToHTML(in); got != want {
			t.Errorf("ToHTML(%q) = %q, want %q", in, got, want)
		}
	}
}

// Untrusted file content must never inject markup or a dangerous scheme.
func TestSafety(t *testing.T) {
	if got := ToHTML("<script>alert(1)</script>"); strings.Contains(got, "<script>") {
		t.Errorf("script tag survived: %q", got)
	}
	// A javascript: link degrades to plain text (no anchor).
	if got := ToHTML("[x](javascript:alert(1))"); strings.Contains(got, "<a ") {
		t.Errorf("javascript: link should not render an anchor: %q", got)
	}
	// Leading control bytes must not smuggle a javascript: scheme past the guard
	// (browsers strip them before resolving the scheme).
	if got := ToHTML("[x](\x01\x02javascript:alert(1))"); strings.Contains(got, "<a ") {
		t.Errorf("control-char javascript: link should be rejected: %q", got)
	}
	// A normal relative/absolute link still works.
	if got := ToHTML("[x](/page)"); !strings.Contains(got, `href="/page"`) {
		t.Errorf("relative link should render: %q", got)
	}
	// A remote image is inert (no <img>, no fetch).
	got := ToHTML("![alt](https://evil.example/x.png)")
	if strings.Contains(got, "<img") || strings.Contains(got, "evil.example") {
		t.Errorf("image should be inert, got %q", got)
	}
	if !strings.Contains(got, "alt") {
		t.Errorf("inert image should keep its alt text, got %q", got)
	}
}
