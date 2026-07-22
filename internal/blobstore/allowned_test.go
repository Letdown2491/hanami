package blobstore

import (
	"context"
	"testing"

	khatrublossom "github.com/fiatjaf/khatru/blossom"
)

// AllOwnedOutside backs peer replication (F18): it must return blobs a member/owner
// holds and EXCLUDE blobs whose only owner is a backup-peer node key, so one peer's
// deposits aren't re-replicated outward to every other peer.
func TestAllOwnedOutside(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	const memberKey, peerKey = "memberpubkey", "peernodekey"
	memberBlob, peerBlob, sharedBlob := hex64('a'), hex64('b'), hex64('c')

	seed := func(sha string, owners ...string) {
		if err := s.StoreBlob(ctx, sha, "", []byte(sha)); err != nil {
			t.Fatal(err)
		}
		for _, o := range owners {
			if err := s.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Size: len(sha)}, o); err != nil {
				t.Fatal(err)
			}
		}
	}
	seed(memberBlob, memberKey)
	seed(peerBlob, peerKey) // owned ONLY by the peer node key
	seed(sharedBlob, memberKey, peerKey)

	got := map[string]bool{}
	for _, b := range s.AllOwnedOutside([]string{peerKey}) {
		got[b.SHA256] = true
	}
	if !got[memberBlob] {
		t.Error("a member-owned blob must be replicated")
	}
	if !got[sharedBlob] {
		t.Error("a blob co-owned by a member must be replicated")
	}
	if got[peerBlob] {
		t.Error("a blob owned ONLY by a peer node key must NOT be re-replicated outward")
	}

	// No exclusions behaves like All().
	if len(s.AllOwnedOutside(nil)) != 3 {
		t.Errorf("AllOwnedOutside(nil) should return all 3 blobs, got %d", len(s.AllOwnedOutside(nil)))
	}

	// PeerBackupUsage counts ONLY the peer-only blob (F17 aggregate cap): the
	// member-owned and co-owned blobs cost the peer nothing.
	if u := s.PeerBackupUsage([]string{peerKey}); u != int64(len(peerBlob)) {
		t.Errorf("PeerBackupUsage = %d, want %d (only the peer-only blob's bytes)", u, len(peerBlob))
	}
	if !s.OverPeerBackupTotal([]string{peerKey}, 50, 0) {
		t.Error("64 peer-only bytes must be over a 50-byte aggregate cap")
	}
	if s.OverPeerBackupTotal([]string{peerKey}, 200, 100) {
		t.Error("64+100 must be under a 200-byte aggregate cap")
	}
	if s.OverPeerBackupTotal([]string{peerKey}, 0, 1_000_000) {
		t.Error("cap 0 means no aggregate limit")
	}
}
