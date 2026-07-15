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
