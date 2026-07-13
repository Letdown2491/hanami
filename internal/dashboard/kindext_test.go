package dashboard

import "testing"

// A meaningful MIME wins; an empty or generic one falls back to the filename
// extension, so a hash-named image/video whose server reported no type still
// classifies (and previews) instead of landing in "Other".
func TestKindAndExtExtensionFallback(t *testing.T) {
	cases := []struct{ mime, name, want string }{
		{"image/jpeg", "whatever", "image"},                // real MIME wins
		{"video/mp4", "x", "video"},                        // real MIME wins
		{"", "clip.mp4", "video"},                          // empty MIME → extension
		{"application/octet-stream", "photo.JPG", "image"}, // generic MIME → extension
		{"", "song.flac", "audio"},                         // extension
		{"", "notes.md", "doc"},                            // extension
		{"application/zip", "a.bin", "archive"},            // real application/* stays archive
		{"application/octet-stream", "blob", "file"},       // generic + no ext → file (not archive)
		{"", "5f3a9c", "file"},                             // no MIME, no ext → file
	}
	for _, c := range cases {
		if k, _ := kindAndExt(c.mime, c.name); k != c.want {
			t.Errorf("kindAndExt(%q, %q) kind = %q, want %q", c.mime, c.name, k, c.want)
		}
	}
}

func TestSniffType(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x00")
	if got := sniffType(png); got != "image/png" {
		t.Errorf("sniffType(png) = %q, want image/png", got)
	}
	if got := sniffType([]byte{0x01, 0x02, 0x03}); got != "" {
		t.Errorf("sniffType(unknown) = %q, want empty (not octet-stream)", got)
	}
}

func TestEffType(t *testing.T) {
	if got := effType("image/png", "video/mp4"); got != "image/png" {
		t.Errorf("effType kept fallback over a real type: %q", got)
	}
	if got := effType("", "video/mp4"); got != "video/mp4" {
		t.Errorf("effType did not fall back: %q", got)
	}
}
