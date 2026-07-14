package blobstore

import (
	"context"
	"testing"

	khatrublossom "github.com/fiatjaf/khatru/blossom"
)

// Release is refcounted: one owner deleting must not remove a blob another owner
// still holds; the bytes go only when the last owner releases.
func TestReleaseRefcountsOwners(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sha := hex64('c')
	data := []byte("shared bytes")
	if err := s.StoreBlob(ctx, sha, "", data); err != nil {
		t.Fatal(err)
	}
	if err := s.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Size: len(data)}, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := s.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Size: len(data)}, "bob"); err != nil {
		t.Fatal(err)
	}

	// Alice releases: bytes remain, because bob still owns the blob.
	if err := s.Release(ctx, sha, "alice"); err != nil {
		t.Fatal(err)
	}
	if !s.Has(sha) {
		t.Fatal("bytes removed while bob still owns the blob")
	}
	if bd, _ := s.Get(ctx, sha); bd == nil {
		t.Fatal("record dropped while bob still owns the blob")
	}

	// Bob releases: last owner gone, so bytes and the index record are removed.
	if err := s.Release(ctx, sha, "bob"); err != nil {
		t.Fatal(err)
	}
	if s.Has(sha) {
		t.Fatal("bytes should be gone after the last owner released")
	}
	if bd, _ := s.Get(ctx, sha); bd != nil {
		t.Fatal("record should be gone after the last owner released")
	}
}

func TestReleaseSingleOwnerRemovesBytes(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sha := hex64('d')
	if err := s.StoreBlob(ctx, sha, "", []byte("solo")); err != nil {
		t.Fatal(err)
	}
	if err := s.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Size: 4}, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := s.Release(ctx, sha, "alice"); err != nil {
		t.Fatal(err)
	}
	if s.Has(sha) {
		t.Fatal("single-owner release should remove the bytes")
	}
}
