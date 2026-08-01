package blobstore

import (
	"context"
	"testing"

	khatrublossom "github.com/fiatjaf/khatru/blossom"
)

// UsedBytes is memoized, so every write that changes a member's owned bytes has to
// invalidate it. This walks each mutation path in turn and asserts the reported
// total actually moved. A path added later without a usedDirty call leaves a member
// enforced against a stale quota total until the process restarts, and the only
// thing that catches that is a case here.
// open is Open with the error checked and the store closed, matching what the rest
// of this package's tests do rather than swallowing a failure into a nil panic.
func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestUsedBytesFollowsEveryMutationPath(t *testing.T) {
	ctx := context.Background()
	keep := func(s *Store, sha, who string, n int) {
		t.Helper()
		if err := s.StoreBlob(ctx, sha, "", make([]byte, n)); err != nil {
			t.Fatal(err)
		}
		if err := s.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Size: n}, who); err != nil {
			t.Fatal(err)
		}
	}
	used := func(s *Store, who string) int64 {
		t.Helper()
		n, err := s.UsedBytes(who)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	t.Run("Keep", func(t *testing.T) {
		s := open(t)
		if got := used(s, "alice"); got != 0 { // primes the cache at zero
			t.Fatalf("fresh store usage = %d, want 0", got)
		}
		keep(s, hex64('a'), "alice", 100)
		if got := used(s, "alice"); got != 100 {
			t.Errorf("after Keep = %d, want 100 (stale memo?)", got)
		}
	})

	t.Run("Delete", func(t *testing.T) {
		s := open(t)
		keep(s, hex64('b'), "alice", 100)
		_ = used(s, "alice")
		if err := s.Delete(ctx, hex64('b'), "alice"); err != nil {
			t.Fatal(err)
		}
		if got := used(s, "alice"); got != 0 {
			t.Errorf("after Delete = %d, want 0", got)
		}
	})

	t.Run("Release", func(t *testing.T) {
		s := open(t)
		keep(s, hex64('c'), "alice", 100)
		_ = used(s, "alice")
		if err := s.Release(ctx, hex64('c'), "alice"); err != nil {
			t.Fatal(err)
		}
		if got := used(s, "alice"); got != 0 {
			t.Errorf("after Release = %d, want 0", got)
		}
	})

	// ReleaseAllFor has two branches: sole-owned blobs go through the orphan
	// transaction, shared ones through a single owner-row delete. Both must
	// invalidate, so cover them separately.
	t.Run("ReleaseAllFor/sole-owned", func(t *testing.T) {
		s := open(t)
		keep(s, hex64('d'), "alice", 100)
		_ = used(s, "alice")
		if _, err := s.ReleaseAllFor(ctx, "alice"); err != nil {
			t.Fatal(err)
		}
		if got := used(s, "alice"); got != 0 {
			t.Errorf("after ReleaseAllFor (sole owner) = %d, want 0", got)
		}
	})

	t.Run("ReleaseAllFor/shared", func(t *testing.T) {
		s := open(t)
		sha := hex64('e')
		keep(s, sha, "alice", 100)
		if err := s.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Size: 100}, "bob"); err != nil {
			t.Fatal(err)
		}
		_ = used(s, "alice")
		if _, err := s.ReleaseAllFor(ctx, "alice"); err != nil {
			t.Fatal(err)
		}
		if got := used(s, "alice"); got != 0 {
			t.Errorf("after ReleaseAllFor (shared blob) = %d, want 0", got)
		}
		// Usage is logical: bob still owns the same bytes and is unaffected.
		if got := used(s, "bob"); got != 100 {
			t.Errorf("bob's usage = %d, want 100", got)
		}
	})
}

// One member's writes must not disturb another's cached total: the generation
// counter is per pubkey, so a busy uploader does not force everyone else to
// re-run the scan the memo exists to avoid.
func TestUsedBytesCacheIsPerPubkey(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	if err := s.StoreBlob(ctx, hex64('f'), "", make([]byte, 50)); err != nil {
		t.Fatal(err)
	}
	if err := s.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: hex64('f'), Size: 50}, "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UsedBytes("bob"); err != nil {
		t.Fatal(err)
	}

	s.usedMu.Lock()
	bobGen := s.usedGen["bob"]
	_, bobCached := s.used["bob"]
	s.usedMu.Unlock()
	if !bobCached {
		t.Fatal("bob's usage should be memoized after a read")
	}

	if err := s.StoreBlob(ctx, hex64('9'), "", make([]byte, 70)); err != nil {
		t.Fatal(err)
	}
	if err := s.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: hex64('9'), Size: 70}, "alice"); err != nil {
		t.Fatal(err)
	}

	s.usedMu.Lock()
	stillCached := s.used["bob"].gen == bobGen && s.usedGen["bob"] == bobGen
	s.usedMu.Unlock()
	if !stillCached {
		t.Error("alice's upload invalidated bob's cached usage")
	}
}
