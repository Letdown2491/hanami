package blobstore

import (
	"context"
	"fmt"
	"sync"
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

// ReleaseAllFor purges a member holding more sole-owned blobs than one chunk
// (releaseChunk), exercising the chunked loop + the shared-ownership cleanup pass:
// every sole-owned blob's bytes go, every shared blob stays, and the tally is exact.
func TestReleaseAllForManyChunks(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	const soleN = releaseChunk*2 + 5 // spans three chunks, last one partial
	sole := make([]string, soleN)
	for i := range sole {
		sha := fmt.Sprintf("%064x", i)
		sole[i] = sha
		if err := s.StoreBlob(ctx, sha, "", []byte("x")); err != nil {
			t.Fatal(err)
		}
		if err := s.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Size: 1}, "alice"); err != nil {
			t.Fatal(err)
		}
	}
	// A handful of blobs alice shares with bob: these must survive the purge.
	shared := []string{fmt.Sprintf("%064x", 1<<20), fmt.Sprintf("%064x", 1<<20+1)}
	for _, sha := range shared {
		if err := s.StoreBlob(ctx, sha, "", []byte("s")); err != nil {
			t.Fatal(err)
		}
		for _, pk := range []string{"alice", "bob"} {
			if err := s.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Size: 1}, pk); err != nil {
				t.Fatal(err)
			}
		}
	}

	freed, err := s.ReleaseAllFor(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if freed != soleN {
		t.Errorf("freed = %d, want %d (every sole-owned blob)", freed, soleN)
	}
	for _, sha := range sole {
		if s.Has(sha) {
			t.Fatalf("sole-owned blob %s… should be gone", sha[:8])
		}
	}
	for _, sha := range shared {
		if !s.Has(sha) {
			t.Fatalf("shared blob %s… must stay (bob still owns it)", sha[:8])
		}
	}
	if u := s.UsageByOwner(); u["alice"] != 0 || u["bob"] != int64(len(shared)) {
		t.Errorf("after purge: alice=%d bob=%d, want alice=0 bob=%d", u["alice"], u["bob"], len(shared))
	}
	if c, _ := s.Stats(); c != len(shared) {
		t.Errorf("store blob count = %d, want %d (only the shared blobs remain)", c, len(shared))
	}
}

// A member purge (ReleaseAllFor) running CONCURRENTLY with other members' Keep/Release
// must stay refcount-correct: a co-owned blob survives (only the purged owner's row goes),
// an unrelated member's concurrent uploads are never lost or wrongly deleted, and the
// purged member's sole-owned blobs are removed. Run under -race to catch data races across
// the chunk boundary. The final state is deterministic regardless of interleaving.
func TestReleaseAllForConcurrent(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	keep := func(sha, pk string) {
		if err := s.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Size: 1}, pk); err != nil {
			t.Error(err)
		}
	}

	const (
		coOwned = 300 // [0,coOwned): alice + bob, bob KEEPS them -> survive
		total   = 900 // [coOwned,total): alice only -> purged
		bobNew  = 300 // [total,total+bobNew): bob only, kept DURING the purge -> survive
	)
	for i := 0; i < total; i++ {
		sha := fmt.Sprintf("%064x", i)
		if err := s.StoreBlob(ctx, sha, "", []byte("x")); err != nil {
			t.Fatal(err)
		}
		keep(sha, "alice")
		if i < coOwned {
			keep(sha, "bob")
		}
	}
	for i := total; i < total+bobNew; i++ {
		if err := s.StoreBlob(ctx, fmt.Sprintf("%064x", i), "", []byte("x")); err != nil {
			t.Fatal(err)
		}
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if _, err := s.ReleaseAllFor(ctx, "alice"); err != nil {
			t.Error(err)
		}
	}()
	go func() {
		defer wg.Done()
		for i := total; i < total+bobNew; i++ { // bob uploads while alice is purged
			keep(fmt.Sprintf("%064x", i), "bob")
		}
	}()
	wg.Wait()

	if u := s.UsageByOwner(); u["alice"] != 0 {
		t.Errorf("alice still owns %d bytes after purge", u["alice"])
	}
	// bob's actual ownership set (List joins blob_owners), to catch a zero-owner orphan
	// row: a surviving blob must still be owned by bob, not just have bytes on disk.
	bobOwns := map[string]bool{}
	ch, err := s.List(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	for d := range ch {
		bobOwns[d.SHA256] = true
	}
	// [0,coOwned) survive via bob; [coOwned,total) purged; [total,total+bobNew) survive via bob.
	for i := 0; i < total+bobNew; i++ {
		sha := fmt.Sprintf("%064x", i)
		survives := i < coOwned || i >= total
		if s.Has(sha) != survives {
			t.Fatalf("blob %d: Has=%v, want %v (co-owned/bob-new survive, alice-only purged)", i, s.Has(sha), survives)
		}
		if survives && !bobOwns[sha] {
			t.Errorf("surviving blob %d has bytes but bob no longer owns it (refcount leak / orphan row)", i)
		}
	}
	if c, _ := s.Stats(); c != coOwned+bobNew {
		t.Errorf("surviving blob count = %d, want %d", c, coOwned+bobNew)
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

// Put stores the bytes and records ownership atomically.
func TestPutStoresAndRecords(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sha := hex64('e')
	body := []byte("put payload")
	if err := s.Put(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Size: len(body), Type: "text/plain"}, "alice", "", body); err != nil {
		t.Fatal(err)
	}
	if !s.Has(sha) {
		t.Error("Put should store the bytes")
	}
	if d, _ := s.Get(ctx, sha); d == nil {
		t.Error("Put should record the index row")
	}
	if u := s.UsageByOwner(); u["alice"] != int64(len(body)) {
		t.Errorf("usage = %d, want %d", u["alice"], len(body))
	}
}

// DeleteBlob refuses to remove bytes an index row still claims (the khatru
// wire-delete gap guard), and GCs them once no row does.
func TestDeleteBlobRespectsIndexRow(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	sha := hex64('f')
	body := []byte("claimed bytes")
	if err := s.Put(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Size: len(body)}, "alice", "", body); err != nil {
		t.Fatal(err)
	}

	// A row still claims the bytes: DeleteBlob must leave them.
	if err := s.DeleteBlob(ctx, sha, ""); err != nil {
		t.Fatal(err)
	}
	if !s.Has(sha) {
		t.Error("DeleteBlob must keep bytes a live index row still claims")
	}

	// khatru's Delete drops the last owner + the row, but never touches bytes.
	if err := s.Delete(ctx, sha, "alice"); err != nil {
		t.Fatal(err)
	}
	if !s.Has(sha) {
		t.Error("Delete removes the index row only, not the bytes")
	}
	// Now no row claims them, so DeleteBlob GCs them.
	if err := s.DeleteBlob(ctx, sha, ""); err != nil {
		t.Fatal(err)
	}
	if s.Has(sha) {
		t.Error("DeleteBlob should GC bytes once no index row claims them")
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
