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

// UsageByOwner sums each owner's bytes; a shared blob counts toward every owner.
func TestUsageByOwner(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	solo, shared := hex64('a'), hex64('b')
	if err := s.StoreBlob(ctx, solo, "", make([]byte, 100)); err != nil {
		t.Fatal(err)
	}
	if err := s.StoreBlob(ctx, shared, "", make([]byte, 30)); err != nil {
		t.Fatal(err)
	}
	must := func(sha string, size int, pk string) {
		if err := s.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Size: size}, pk); err != nil {
			t.Fatal(err)
		}
	}
	must(solo, 100, "alice")
	must(shared, 30, "alice")
	must(shared, 30, "bob")

	u := s.UsageByOwner()
	if u["alice"] != 130 {
		t.Errorf("alice usage = %d, want 130 (100 solo + 30 shared)", u["alice"])
	}
	if u["bob"] != 30 {
		t.Errorf("bob usage = %d, want 30 (shared counts for bob too)", u["bob"])
	}
}

// ReleaseAllFor frees the blobs a member solely owns and keeps blobs another
// member also owns.
func TestReleaseAllFor(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	solo, shared := hex64('a'), hex64('b')
	if err := s.StoreBlob(ctx, solo, "", []byte("solo")); err != nil {
		t.Fatal(err)
	}
	if err := s.StoreBlob(ctx, shared, "", []byte("shared")); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct{ sha, pk string }{{solo, "alice"}, {shared, "alice"}, {shared, "bob"}} {
		if err := s.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: x.sha, Size: 4}, x.pk); err != nil {
			t.Fatal(err)
		}
	}

	freed, err := s.ReleaseAllFor(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if freed != 1 {
		t.Errorf("freed = %d, want 1 (only the solo blob)", freed)
	}
	if s.Has(solo) {
		t.Error("alice's solo blob should be gone")
	}
	if !s.Has(shared) {
		t.Error("shared blob must stay, bob still owns it")
	}
	if u := s.UsageByOwner(); u["alice"] != 0 || u["bob"] != 4 {
		t.Errorf("after purge: alice=%d bob=%d, want alice=0 bob=4", u["alice"], u["bob"])
	}
}

// OverQuota: unlimited allows anything; over the limit rejects; an already-owned
// blob is free even when the member is over quota.
func TestOverQuota(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	owned := hex64('a')
	if err := s.StoreBlob(ctx, owned, "", make([]byte, 100)); err != nil {
		t.Fatal(err)
	}
	if err := s.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: owned, Size: 100}, "alice"); err != nil {
		t.Fatal(err)
	}

	// quota 0 = unlimited: never over, whatever the size.
	if s.OverQuota("alice", hex64('z'), 1<<40, 0) {
		t.Error("quota 0 should be unlimited")
	}
	// alice already uses 100. Adding 50 with a 120 quota exceeds.
	if !s.OverQuota("alice", hex64('z'), 50, 120) {
		t.Error("100 used + 50 new > 120 quota should be over")
	}
	// Adding 50 with a 200 quota fits.
	if s.OverQuota("alice", hex64('z'), 50, 200) {
		t.Error("100 used + 50 new <= 200 quota should fit")
	}
	// Re-storing the blob alice already owns is free even under a tiny quota.
	if s.OverQuota("alice", owned, 100, 10) {
		t.Error("a blob the member already owns must not trip the quota")
	}
	// A different member starts at 0 usage.
	if s.OverQuota("bob", hex64('z'), 50, 120) {
		t.Error("bob has no usage; 50 <= 120 should fit")
	}
}

// A fresh store opens empty.
func TestOpenFresh(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if c, b := s.Stats(); c != 0 || b != 0 {
		t.Errorf("fresh store should be empty, got count=%d bytes=%d", c, b)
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
