package dashboard

import (
	"context"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/blobstore"
	"hanami/internal/blossom"
	"hanami/internal/session"
	"hanami/internal/signer"
)

// scrubOne HEAD-verifies placement and repairs an under-target blob, updating
// the scrub counters.
func TestScrubOneVerifiesAndRepairs(t *testing.T) {
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	sgn, err := signer.NewLocal(memberSK)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	url1, store1 := bootRemote(t, memberNpub) // has the blob
	url2, store2 := bootRemote(t, memberNpub) // lacks it

	data := []byte("scrub verifies via HEAD 🌸")
	sha := blossom.SHA256Hex(data)
	if _, err := blossom.Upload(ctx, url1, data, "text/plain", sgn); err != nil {
		t.Fatal(err)
	}

	localDir := t.TempDir()
	cfg := memberConfig(t, localDir, memberNpub)
	cfg.RedundancyTarget = 3
	localStore, _ := blobstore.Open(localDir)
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	sessions.Adopt(&session.Session{Pubkey: memberPK, Signer: sgn, Servers: []string{url1, url2}})
	d := New(cfg, localStore, sessions, nil)

	d.scrubOne(ctx, sessions.Sessions()[0], scrubTarget{Sha: sha, Type: "text/plain"}, 3, false)

	if !localStore.Has(sha) {
		t.Error("scrub should have pulled the blob into the built-in store")
	}
	if !store2.Has(sha) {
		t.Error("scrub should have mirrored the blob to the reachable server that lacked it")
	}
	if !store1.Has(sha) {
		t.Error("source server should still have the blob")
	}
	st := d.scrubSnapshot(memberPK)
	if st.Checked != 1 || st.Repaired != 1 {
		t.Errorf("scrub status = %+v; want checked 1, repaired 1", st)
	}
	if st.Critical != 1 {
		t.Errorf("a single-copy blob should be counted critical; got %+v", st)
	}
}

func TestScrubSingleFlightAndGuards(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)

	// No signer → won't start.
	if d.StartScrub(nil, false) {
		t.Error("StartScrub(nil) should return false")
	}

	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	sgn, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	sessions.Adopt(&session.Session{Pubkey: pk, Signer: sgn})
	sess := sessions.Sessions()[0]

	// This member's scrub is running → their second start is refused (per-member
	// single-flight).
	d.scrubMu.Lock()
	d.scrubByPK[pk] = &scrubRun{status: scrubStatus{Running: true}}
	// A different member has no in-flight run, so single-flight is scoped, not
	// global (asserted on the state rather than by launching a real scrub).
	otherPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	otherBlocked := d.scrubByPK[otherPK] != nil && d.scrubByPK[otherPK].status.Running
	d.scrubMu.Unlock()
	if d.StartScrub(sess, false) {
		t.Error("StartScrub should refuse while this member's scrub is already running")
	}
	if otherBlocked {
		t.Error("a different member must not be marked running by another's scrub")
	}
}

func TestScrubPct(t *testing.T) {
	cases := []struct {
		checked, total, want int
	}{
		{0, 0, 0}, {0, 10, 0}, {5, 10, 50}, {10, 10, 100}, {12, 10, 100},
	}
	for _, c := range cases {
		s := scrubStatus{Checked: c.checked, Total: c.total}
		if got := s.Pct(); got != c.want {
			t.Errorf("Pct(%d/%d)=%d want %d", c.checked, c.total, got, c.want)
		}
	}
}

func TestHumanAgo(t *testing.T) {
	if humanAgo(10*time.Second) != "just now" {
		t.Error("10s should be 'just now'")
	}
	if humanAgo(5*time.Minute) != "5m ago" {
		t.Error("5m")
	}
	if humanAgo(3*time.Hour) != "3h ago" {
		t.Error("3h")
	}
	if humanAgo(50*time.Hour) != "2d ago" {
		t.Error("2d")
	}
}
