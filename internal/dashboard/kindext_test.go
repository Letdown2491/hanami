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

// Display resolves MIME and upload time from the per-owner drive node first, falling
// back to the shared blob row only for a blob with no node (unindexed). So a co-owner of
// the identical bytes can't shift another owner's shown type or timestamp: at the display
// sites the node value (first arg) wins, and preferUploaded prefers the node time.
func TestOwnerMetadataWinsOverSharedRow(t *testing.T) {
	// node type present -> wins over whatever the shared row holds.
	if got := effType("audio/mpeg", "application/zip"); got != "audio/mpeg" {
		t.Errorf("node type should win over the shared row, got %q", got)
	}
	// no node (unindexed) -> shared row is the only source.
	if got := effType("", "application/zip"); got != "application/zip" {
		t.Errorf("unindexed blob should fall back to the shared row, got %q", got)
	}
	if got := preferUploaded(1700, 9999); got != 1700 {
		t.Errorf("node upload time should win, got %d", got)
	}
	if got := preferUploaded(0, 9999); got != 9999 {
		t.Errorf("no node time should fall back to the shared row, got %d", got)
	}
}
