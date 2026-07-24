package dashboard

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// looksLikeSVG judges by content, not a declared type, so a mislabeled file is handled
// by what it actually is. Raster headers and plain text must NOT match.
func TestLooksLikeSVG(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want bool
	}{
		{"plain svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect/></svg>`), true},
		{"xml prolog", []byte("<?xml version=\"1.0\"?>\n<svg><g/></svg>"), true},
		{"uppercase", []byte("<SVG></SVG>"), true},
		{"leading whitespace", []byte("  \n\t<svg/>"), true},
		{"png header", []byte("\x89PNG\r\n\x1a\nIHDR................"), false},
		{"jpeg header", []byte("\xff\xd8\xff\xe0\x00\x10JFIF"), false},
		{"plain text", []byte("hello world, definitely not an image"), false},
		{"empty", []byte{}, false},
	}
	for _, c := range cases {
		if got := looksLikeSVG(c.data); got != c.want {
			t.Errorf("%s: looksLikeSVG = %v, want %v", c.name, got, c.want)
		}
	}
}

// serveSVG must render inline as an image but lock down active content: an SVG can carry
// scripts/external refs, so the CSP has to block them (this is the guard that lets us
// serve SVGs inline without reopening the wire-XSS the audit closed).
func TestServeSVGIsScriptLocked(t *testing.T) {
	rec := httptest.NewRecorder()
	body := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><circle r="1"/></svg>`)
	serveSVG(rec, body)

	if ct := rec.Header().Get("content-type"); ct != "image/svg+xml" {
		t.Errorf("content-type = %q, want image/svg+xml (else <img> won't render it)", ct)
	}
	csp := rec.Header().Get("content-security-policy")
	if !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("CSP must block scripts/resources via default-src 'none': %q", csp)
	}
	if !strings.Contains(csp, "sandbox") {
		t.Errorf("CSP must sandbox the document (blocks scripts on direct navigation): %q", csp)
	}
	if rec.Header().Get("x-content-type-options") != "nosniff" {
		t.Error("missing x-content-type-options: nosniff")
	}
	if rec.Body.String() != string(body) {
		t.Error("serveSVG must stream the SVG bytes verbatim")
	}
}
