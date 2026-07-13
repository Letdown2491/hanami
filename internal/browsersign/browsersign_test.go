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
		req, ok := hub.Next(context.Background())
		if !ok {
			return
		}
		ev := req.Event
		ev.PubKey = pk
		_ = ev.Sign(sk)
		hub.Deliver(Result{ID: req.ID, Event: ev})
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
		req, _ := hub.Next(context.Background())
		ev := req.Event
		_ = ev.Sign(sk) // signs as a different key
		hub.Deliver(Result{ID: req.ID, Event: ev})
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
