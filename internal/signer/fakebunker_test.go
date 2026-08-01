package signer_test

import (
	"context"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/fiatjaf/khatru"
	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip46"
)

// startFakeBunker runs a NIP-46 signer against an in-process khatru relay and
// returns the bunker:// URI a client would be handed.
//
// Every live bunker test needs the same scaffolding: a relay, a subscription
// filtered to the signer's pubkey, a goroutine answering requests, and a settle
// wait before the client dials. That was copied into each test, so the 2s settle
// window and the filter shape (one design decision) existed in three places and
// had to be changed in lockstep. The only thing that actually varies is how the
// far end answers, which is what respond supplies.
//
// respond returns the event to publish and whether to publish at all, so a
// responder can drop a request rather than being forced to invent a reply.
func startFakeBunker(t *testing.T, ctx context.Context, sk string, respond func(*nostr.Event) (nostr.Event, bool)) string {
	t.Helper()
	srv := httptest.NewServer(khatru.NewRelay())
	t.Cleanup(srv.Close)
	wsURL := strings.Replace(srv.URL, "http://", "ws://", 1)

	pub, err := nostr.GetPublicKey(sk)
	if err != nil {
		t.Fatalf("fake bunker pubkey: %v", err)
	}
	conn, err := nostr.RelayConnect(ctx, wsURL)
	if err != nil {
		t.Fatalf("fake bunker relay connect: %v", err)
	}
	sub, err := conn.Subscribe(ctx, nostr.Filters{{
		Kinds: []int{nostr.KindNostrConnect},
		Tags:  nostr.TagMap{"p": []string{pub}},
	}})
	if err != nil {
		t.Fatalf("fake bunker subscribe: %v", err)
	}
	go func() {
		for ev := range sub.Events {
			if out, ok := respond(ev); ok {
				_ = conn.Publish(ctx, out)
			}
		}
	}()
	// Let the subscription settle before the client dials, or the first request can
	// be published before the signer is listening for it.
	select {
	case <-sub.EndOfStoredEvents:
	case <-time.After(2 * time.Second):
	}
	return "bunker://" + pub + "?relay=" + url.QueryEscape(wsURL)
}

// honestSigner answers as a real bunker holding sk: it is go-nostr's own
// StaticKeySigner, adapted to the responder shape.
func honestSigner(ctx context.Context, sk string) func(*nostr.Event) (nostr.Event, bool) {
	bunker := nip46.NewStaticKeySigner(sk)
	return func(ev *nostr.Event) (nostr.Event, bool) {
		_, _, resp, err := bunker.HandleRequest(ctx, ev)
		if err != nil {
			return nostr.Event{}, false
		}
		return resp, true
	}
}
