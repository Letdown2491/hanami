package blossom

import "testing"

func TestParseQuery(t *testing.T) {
	img := BlobDescriptor{SHA256: "aa11", Type: "image/png", URL: "http://s/aa11"}
	vid := BlobDescriptor{SHA256: "bb22", Type: "video/mp4", URL: "http://s/bb22"}
	pdf := BlobDescriptor{SHA256: "cc33", Type: "application/pdf", URL: "http://s/cc33"}

	cases := []struct {
		query string
		blob  BlobDescriptor
		want  bool
	}{
		{"", img, true},                   // empty query => nil predicate (handled by caller)
		{"is:image", img, true},           //
		{"is:image", vid, false},          //
		{"is:video", vid, true},           //
		{"is:doc", pdf, true},             // application/* counts as doc
		{"type:png", img, true},           //
		{"type:png", vid, false},          //
		{"aa11", img, true},               // plain text matches sha
		{"-is:image", vid, true},          // negation
		{"-is:image", img, false},         //
		{"not:video", img, true},          //
		{"is:image type:png", img, true},  // AND
		{"is:image type:mp4", img, false}, // AND fails
	}
	for _, c := range cases {
		p := ParseQuery(c.query)
		if p == nil {
			if c.query != "" {
				t.Errorf("ParseQuery(%q) = nil, want predicate", c.query)
			}
			continue
		}
		if got := p(c.blob); got != c.want {
			t.Errorf("ParseQuery(%q)(%s) = %v, want %v", c.query, c.blob.Type, got, c.want)
		}
	}
}
