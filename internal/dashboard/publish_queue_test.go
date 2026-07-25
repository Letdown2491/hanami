package dashboard

import (
	"context"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/session"
)

// A node edited again while its previous version still waits in the drive-publish queue is
// COALESCED: the newer version replaces the queued one in place (no second slot), so only
// the latest version of any node is ever pushed and a bulk edit can't multiply the backlog.
func TestDrivePushCoalescesPerNode(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	sess := &session.Session{Pubkey: strings.Repeat("a", 64), Relays: []string{"wss://r"}}

	v1 := nostr.Event{PubKey: sess.Pubkey, Kind: 30630, CreatedAt: 100, Tags: nostr.Tags{{"d", "nodeX"}}}
	key := drivePushKey(&v1)
	// Simulate v1 already queued (holding a slot) without a live order entry, so no worker
	// can race the assertion.
	d.drivePubMu.Lock()
	d.drivePubQueue[key] = drivePush{sess: sess, ev: v1}
	d.drivePubMu.Unlock()

	v2 := v1
	v2.CreatedAt = 200
	d.enqueueDrivePush(sess, v2) // same node: must replace in place, not add a slot

	d.drivePubMu.Lock()
	got := d.drivePubQueue[key]
	d.drivePubMu.Unlock()
	if got.ev.CreatedAt != 200 {
		t.Fatalf("queued entry should be the NEWER version, got created_at=%d", got.ev.CreatedAt)
	}
	if len(d.drivePubOrder) != 0 {
		t.Fatalf("a coalesced update must not spend an order slot, %d queued", len(d.drivePubOrder))
	}
}

// When the order queue is full (distinct nodes pending against a dead relay), the overflow
// is dropped to the vault reseed WITHOUT blocking the mutation. Uses a bare Dashboard (no
// workers) so the full-queue state is deterministic.
func TestDrivePushOverflowDoesNotBlock(t *testing.T) {
	d := &Dashboard{drivePubQueue: map[string]drivePush{}, drivePubOrder: make(chan string, 1)}
	sess := &session.Session{Pubkey: strings.Repeat("b", 64), Relays: []string{"wss://r"}}
	d.drivePubOrder <- "occupied" // the queue is at capacity

	ev := nostr.Event{PubKey: sess.Pubkey, Kind: 30630, CreatedAt: 100, Tags: nostr.Tags{{"d", "overflow"}}}
	done := make(chan struct{})
	go func() { d.enqueueDrivePush(sess, ev); close(done) }()
	select {
	case <-done: // returned immediately: dropped to the reseed, never blocked
	case <-t.Context().Done():
		t.Fatal("enqueueDrivePush blocked on a full queue")
	}
	d.drivePubMu.Lock()
	_, still := d.drivePubQueue[drivePushKey(&ev)]
	d.drivePubMu.Unlock()
	if still {
		t.Fatal("an overflowed entry must be removed from the queue map (left to the reseed)")
	}
}
