package browsersign

import (
	"context"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"
)

// A round-trip: the daemon asks to sign, a fake browser signs with the real key
// and delivers, and SignEvent returns the verified signed event.
func TestHubSignRoundTrip(t *testing.T) {
	sk := nostr.GeneratePrivateKey()
	pk, _ := nostr.GetPublicKey(sk)
	hub := NewHub()
	sgn := hub.NewSigner(pk)

	go func() {
		req, ok := hub.Next(context.Background(), pk)
		if !ok {
			return
		}
		ev := req.Event
		ev.PubKey = pk
		_ = ev.Sign(sk)
		hub.Deliver(pk, Result{ID: req.ID, Event: ev})
	}()

	ev := &nostr.Event{Kind: 1, CreatedAt: nostr.Now(), Content: "hello"}
	if err := sgn.SignEvent(context.Background(), ev); err != nil {
		t.Fatalf("SignEvent: %v", err)
	}
	if ev.PubKey != pk || ev.Sig == "" {
		t.Fatalf("event not signed: %+v", ev)
	}
	if ok, _ := ev.CheckSignature(); !ok {
		t.Error("signature does not verify")
	}
}

// An event delivered with the wrong key is rejected (a browser can't sign as
// someone else).
func TestHubRejectsWrongKey(t *testing.T) {
	sk := nostr.GeneratePrivateKey()
	hub := NewHub()
	sgn := hub.NewSigner("00expected")

	go func() {
		req, _ := hub.Next(context.Background(), "00expected")
		ev := req.Event
		_ = ev.Sign(sk) // signs as a different key
		hub.Deliver("00expected", Result{ID: req.ID, Event: ev})
	}()

	if err := sgn.SignEvent(context.Background(), &nostr.Event{Kind: 1}); err == nil {
		t.Error("expected rejection when the browser signs as an unexpected key")
	}
}

// With no browser polling, a signing call times out rather than hanging forever.
func TestHubTimesOutWithoutBrowser(t *testing.T) {
	hub := NewHub()
	sgn := hub.NewSigner("pk")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := sgn.SignEvent(ctx, &nostr.Event{Kind: 1}); err == nil {
		t.Error("expected a timeout error without a browser")
	}
}

// A sign that arrives while the single poller is momentarily absent (busy with another
// job, or between poll cycles) is QUEUED for the returning poller instead of fast-failing,
// as long as the browser polled recently. Here the poller comes back after 500ms, well past
// the 300ms no-poller grace, yet the sign still succeeds because a poll happened just before.
// Regression for the "browser signer not connected" storm when concurrent external-server
// /list auths raced the one poll loop.
func TestHubQueuesForRecentPoller(t *testing.T) {
	sk := nostr.GeneratePrivateKey()
	pk, _ := nostr.GetPublicKey(sk)
	hub := NewHub()
	sgn := hub.NewSigner(pk)

	// One poll cycle registers recent activity, then returns with no job (pollers back to
	// 0): exactly the state while the browser is between cycles or busy signing elsewhere.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	hub.Next(ctx, pk)
	cancel()

	// The poller only returns after 500ms, past the 300ms grace. The old fast-fail would
	// have returned ErrNoBrowser before this.
	go func() {
		time.Sleep(500 * time.Millisecond)
		req, ok := hub.Next(context.Background(), pk)
		if !ok {
			return
		}
		ev := req.Event
		ev.PubKey = pk
		_ = ev.Sign(sk)
		hub.Deliver(pk, Result{ID: req.ID, Event: ev})
	}()

	ev := &nostr.Event{Kind: 1, CreatedAt: nostr.Now(), Content: "queued"}
	if err := sgn.SignEvent(context.Background(), ev); err != nil {
		t.Fatalf("a recently-polled browser should queue the sign, not fast-fail: %v", err)
	}
	if ok, _ := ev.CheckSignature(); !ok {
		t.Error("queued sign did not produce a valid signature")
	}
}

// Connected applies the recent-activity rule (not the instantaneous poller count): false
// before any poll, true while polling, and STILL true just after a poll cycle ends (the
// between-cycles / busy-signing window that made the raw Polling() count flash the
// reconnect banner mid-session). A posted result also counts as activity.
func TestConnectedUsesFreshness(t *testing.T) {
	hub := NewHub()
	pk := "pkconn"
	if hub.Connected(pk) {
		t.Error("never-polled pubkey must not read as connected")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	hub.Next(ctx, pk) // one poll cycle, then pollers back to 0
	cancel()
	if hub.Polling(pk) {
		t.Fatal("precondition: poller count should be 0 between cycles")
	}
	if !hub.Connected(pk) {
		t.Error("a recently-polled browser must read as connected between cycles")
	}
	// A delivered result refreshes the window too (the browser is alive even if the job
	// it answers already timed out).
	hub2 := NewHub()
	hub2.Deliver("pkdeliver", Result{ID: "nosuch"})
	if !hub2.Connected("pkdeliver") {
		t.Error("a browser that just posted a result must read as connected")
	}
}

// Per-member isolation: one member's job is only ever routed to that member's
// poller, and a result posted under a different member's pubkey is ignored.
func TestHubPerPubkeyIsolation(t *testing.T) {
	skA := nostr.GeneratePrivateKey()
	pkA, _ := nostr.GetPublicKey(skA)
	pkB, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	hub := NewHub()
	sgnA := hub.NewSigner(pkA)

	// B's poller must never receive A's job.
	bGotJob := make(chan struct{}, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		if _, ok := hub.Next(ctx, pkB); ok {
			bGotJob <- struct{}{}
		}
	}()

	go func() {
		req, ok := hub.Next(context.Background(), pkA)
		if !ok {
			return
		}
		ev := req.Event
		ev.PubKey = pkA
		_ = ev.Sign(skA)
		// A result injected under the wrong pubkey must be ignored by the gate; if
		// it weren't, A would receive this error and SignEvent would fail.
		hub.Deliver(pkB, Result{ID: req.ID, Error: "injected by the wrong member"})
		hub.Deliver(pkA, Result{ID: req.ID, Event: ev})
	}()

	ev := &nostr.Event{Kind: 1, CreatedAt: nostr.Now(), Content: "iso"}
	if err := sgnA.SignEvent(context.Background(), ev); err != nil {
		t.Fatalf("A's own poller + delivery should succeed (gate must ignore B's inject): %v", err)
	}

	select {
	case <-bGotJob:
		t.Error("B's poller received A's job: cross-member routing leak")
	default:
	}
}

// A job whose waiter already timed out is never handed to a browser: the next poll skips
// it (no wasted extension work / approval prompts for a result nobody is waiting on).
func TestNextSkipsExpiredJobs(t *testing.T) {
	hub := NewHub()
	pk := "pkexpire"

	// A sign whose do() gives up in 50ms leaves its (expired) job in the queue.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	_ = hub.NewSigner(pk).SignEvent(ctx, &nostr.Event{Kind: 1}) // errors; job may linger
	cancel()
	time.Sleep(80 * time.Millisecond) // ensure the deadline has passed

	nctx, ncancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer ncancel()
	if req, ok := hub.Next(nctx, pk); ok {
		t.Fatalf("an expired job must not be handed to the browser, got %+v", req)
	}
}
