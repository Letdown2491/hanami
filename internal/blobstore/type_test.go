package blobstore

import (
	"context"
	"strings"
	"testing"

	khatrublossom "github.com/fiatjaf/khatru/blossom"
)

// PNG signature so http.DetectContentType returns image/png.
var pngBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x00\x00\x00\x00\x00")

func hex64(c byte) string { return strings.Repeat(string(c), 64) }

// A repair that lacks the content-type must not blank a good one already stored.
func TestKeepDoesNotDowngradeType(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sha := hex64('a')
	if err := s.StoreBlob(ctx, sha, "", pngBytes); err != nil {
		t.Fatal(err)
	}
	if err := s.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Type: "image/png", Size: len(pngBytes)}, "pk"); err != nil {
		t.Fatal(err)
	}
	// A later repair-style Keep with an empty type must preserve image/png.
	if err := s.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Type: "", Size: len(pngBytes)}, "pk"); err != nil {
		t.Fatal(err)
	}
	for _, b := range s.All() {
		if b.SHA256 == sha && b.Type != "image/png" {
			t.Fatalf("type downgraded to %q, want image/png", b.Type)
		}
	}
}

// BackfillTypes sniffs a real content-type onto a typeless stored blob.
func TestBackfillTypesSniffs(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sha := hex64('b')
	if err := s.StoreBlob(ctx, sha, "", pngBytes); err != nil {
		t.Fatal(err)
	}
	// Stored with no type, as an early durability repair would.
	if err := s.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Type: "", Size: len(pngBytes)}, "pk"); err != nil {
		t.Fatal(err)
	}
	n, err := s.BackfillTypes()
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("backfilled %d blobs, want 1", n)
	}
	got := ""
	for _, b := range s.All() {
		if b.SHA256 == sha {
			got = b.Type
		}
	}
	if got != "image/png" {
		t.Fatalf("type after backfill = %q, want image/png", got)
	}
}
