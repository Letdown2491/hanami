package privatelist

import (
	"testing"

	"github.com/nbd-wtf/go-nostr"
)

func TestDecodePublicFileEvent(t *testing.T) {
	ev := &nostr.Event{Kind: PublicFileKind, Tags: nostr.Tags{
		{"d", testSHA}, {"x", testSHA},
		{"name", "diagram.png"}, {"m", "image/png"}, {"size", "482113"},
		{"dim", "1920x1080"}, {"alt", "diagram.png"},
		{"server", "https://s.example"}, {"server", "https://cdn.example"},
	}}
	m := DecodePublicFileEvent(ev)
	if m == nil {
		t.Fatal("decode returned nil")
	}
	if m.SHA256 != testSHA || m.Name != "diagram.png" || m.Type != "image/png" {
		t.Fatalf("bad meta: %+v", m)
	}
	if m.Size == nil || *m.Size != 482113 {
		t.Errorf("size = %v, want 482113", m.Size)
	}
	if m.Dim != "1920x1080" || m.Alt != "diagram.png" {
		t.Errorf("dim/alt = %q/%q", m.Dim, m.Alt)
	}
	if len(m.Servers) != 2 {
		t.Errorf("servers = %v, want 2", m.Servers)
	}
	// No blob address → nil.
	if DecodePublicFileEvent(&nostr.Event{Kind: PublicFileKind, Tags: nostr.Tags{{"name", "x"}}}) != nil {
		t.Error("event without d/x should decode to nil")
	}
}

func TestPublicFileTagsRoundTrip(t *testing.T) {
	size := int64(100)
	in := FileMeta{SHA256: testSHA, Name: "a.png", Type: "image/png", Size: &size, Dim: "10x20", Servers: []string{"https://s.example"}}
	ev := &nostr.Event{Kind: PublicFileKind, Tags: PublicFileTags(in)}

	// d must equal x (relay-enforced dedup) and both must be the sha.
	if d := firstTag(ev.Tags, "d"); d != testSHA {
		t.Errorf("d = %q, want %q", d, testSHA)
	}
	if x := firstTag(ev.Tags, "x"); x != testSHA {
		t.Errorf("x = %q, want %q", x, testSHA)
	}
	// alt defaults to name when unset.
	if alt := firstTag(ev.Tags, "alt"); alt != "a.png" {
		t.Errorf("alt = %q, want name fallback a.png", alt)
	}
	out := DecodePublicFileEvent(ev)
	if out == nil || out.Name != in.Name || out.Type != in.Type || out.Dim != in.Dim {
		t.Fatalf("round-trip mismatch: in=%+v out=%+v", in, out)
	}
	if out.Size == nil || *out.Size != size {
		t.Errorf("size round-trip = %v, want %d", out.Size, size)
	}
}

// The private twin now carries ox/dim/alt in its encrypted payload.
func TestDecodeFileEventOxDimAlt(t *testing.T) {
	key := "ab"
	payload := `[["x","` + testSHA + `"],["encryption-algorithm","aes-gcm"],` +
		`["decryption-key","` + rep(key, 32) + `"],["decryption-nonce","` + rep(key, 12) + `"],` +
		`["name","p.png"],["ox","` + testSHA + `"],["dim","640x480"],["alt","a picture"]]`
	ev := &nostr.Event{Kind: FileKind, Content: payload, Tags: nostr.Tags{{"d", testSHA}}}
	e := DecodeFileEvent(ev, "pub", identity)
	if e == nil {
		t.Fatal("decode returned nil")
	}
	if e.PlainSHA != testSHA || e.Dim != "640x480" || e.Alt != "a picture" {
		t.Errorf("ox/dim/alt = %q/%q/%q", e.PlainSHA, e.Dim, e.Alt)
	}
}

func rep(s string, n int) string {
	out := ""
	for i := 0; i < n; i++ {
		out += s
	}
	return out
}
