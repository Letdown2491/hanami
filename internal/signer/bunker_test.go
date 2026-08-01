package signer_test

import (
	"context"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/fiatjaf/khatru"
	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip46"

	"hanami/internal/signer"
)

// skipUnlessBunkerE2E gates the live NIP-46 end-to-end tests. They drive
// go-nostr's nip46 BunkerClient over its SimplePool, which has a send-on-closed-
// channel race in its own goroutine (client.go:150-151 Loads a listener the
// request path is concurrently Delete+close-ing at client.go:261-262): a
// duplicate/racing NIP-46 response can PANIC the whole test binary, not just trip
// -race. That's a go-nostr bug, not hanami's, so these opt in via
// HANAMI_BUNKER_E2E=1 to keep `go test ./...` deterministic; hanami's own bunker
// wiring is covered by the fast unit tests.
func skipUnlessBunkerE2E(t *testing.T) {
	t.Helper()
	if raceEnabled {
		t.Skip("go-nostr nip46/SimplePool has internal data races under -race; unrelated to hanami")
	}
	if os.Getenv("HANAMI_BUNKER_E2E") != "1" {
		t.Skip("live NIP-46 e2e: opt in with HANAMI_BUNKER_E2E=1 (go-nostr nip46 can panic on a duplicate response)")
	}
}

// End-to-end keyless signing, fully in-process: a khatru relay carries the
// NIP-46 traffic, a StaticKeySigner plays the user's remote bunker (holding the
// nsec), and hanami's BunkerSigner is the client (holding only an ephemeral
// key). Proves hanami can sign and NIP-44 decrypt on the user's behalf without
// ever touching the secret key.
func TestBunkerSignerEndToEnd(t *testing.T) {
	skipUnlessBunkerE2E(t)

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	// In-process relay.
	relay := khatru.NewRelay()
	srv := httptest.NewServer(relay)
	defer srv.Close()
	wsURL := strings.Replace(srv.URL, "http://", "ws://", 1)

	// The "user" bunker: holds the nsec, answers NIP-46 requests.
	userSK := nostr.GeneratePrivateKey()
	userPub, _ := nostr.GetPublicKey(userSK)
	bunker := nip46.NewStaticKeySigner(userSK)

	bconn, err := nostr.RelayConnect(ctx, wsURL)
	if err != nil {
		t.Fatalf("bunker relay connect: %v", err)
	}
	sub, err := bconn.Subscribe(ctx, nostr.Filters{{
		Kinds: []int{nostr.KindNostrConnect},
		Tags:  nostr.TagMap{"p": []string{userPub}},
	}})
	if err != nil {
		t.Fatalf("bunker subscribe: %v", err)
	}
	go func() {
		for ev := range sub.Events {
			_, _, response, err := bunker.HandleRequest(ctx, ev)
			if err != nil {
				continue
			}
			_ = bconn.Publish(ctx, response)
		}
	}()
	// Let the subscription settle before the client dials.
	select {
	case <-sub.EndOfStoredEvents:
	case <-time.After(2 * time.Second):
	}

	// The hanami client: an ephemeral key + a bunker:// URL pointing at the relay.
	clientSK := nostr.GeneratePrivateKey()
	pool := nostr.NewSimplePool(ctx)
	bunkerURL := "bunker://" + userPub + "?relay=" + url.QueryEscape(wsURL)

	// Metadata rides along on connect; a real signer would show "Hanami" instead
	// of this client's raw pubkey.
	bs, err := signer.ConnectBunker(ctx, clientSK, bunkerURL, pool,
		signer.ClientMetadata{Name: "Hanami", URL: "https://files.example"})
	if err != nil {
		t.Fatalf("ConnectBunker: %v", err)
	}

	// 1) The client learns the user's pubkey through the bunker.
	if bs.PublicKey() != userPub {
		t.Fatalf("PublicKey() = %s, want %s", bs.PublicKey(), userPub)
	}

	// 2) Sign an event via the bunker, the signature must be the user's.
	ev := &nostr.Event{Kind: 1, CreatedAt: nostr.Now(), Content: "signed via bunker 🌸", Tags: nostr.Tags{}}
	if err := bs.SignEvent(ctx, ev); err != nil {
		t.Fatalf("bunker SignEvent: %v", err)
	}
	if ev.PubKey != userPub {
		t.Fatalf("signed event pubkey = %s, want %s", ev.PubKey, userPub)
	}
	if ok, _ := ev.CheckSignature(); !ok {
		t.Fatal("bunker-signed event has an invalid signature")
	}

	// 3) NIP-44 self round-trip through the bunker (the private-list path).
	ciphertext, err := bs.NIP44Encrypt(ctx, userPub, "private list payload")
	if err != nil {
		t.Fatalf("bunker NIP44Encrypt: %v", err)
	}
	plain, err := bs.NIP44Decrypt(ctx, userPub, ciphertext)
	if err != nil {
		t.Fatalf("bunker NIP44Decrypt: %v", err)
	}
	if plain != "private list payload" {
		t.Fatalf("nip44 round-trip = %q, want %q", plain, "private list payload")
	}
}

// RestoreBunker rebuilds a working signer from a persisted client key WITHOUT
// re-sending `connect`, proving a daemon restart keeps the user signed in.
func TestRestoreBunkerReconnects(t *testing.T) {
	skipUnlessBunkerE2E(t)

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	relay := khatru.NewRelay()
	srv := httptest.NewServer(relay)
	defer srv.Close()
	wsURL := strings.Replace(srv.URL, "http://", "ws://", 1)

	userSK := nostr.GeneratePrivateKey()
	userPub, _ := nostr.GetPublicKey(userSK)
	bunker := nip46.NewStaticKeySigner(userSK)

	bconn, err := nostr.RelayConnect(ctx, wsURL)
	if err != nil {
		t.Fatalf("bunker relay connect: %v", err)
	}
	sub, err := bconn.Subscribe(ctx, nostr.Filters{{
		Kinds: []int{nostr.KindNostrConnect},
		Tags:  nostr.TagMap{"p": []string{userPub}},
	}})
	if err != nil {
		t.Fatalf("bunker subscribe: %v", err)
	}
	go func() {
		for ev := range sub.Events {
			_, _, response, err := bunker.HandleRequest(ctx, ev)
			if err == nil {
				_ = bconn.Publish(ctx, response)
			}
		}
	}()
	select {
	case <-sub.EndOfStoredEvents:
	case <-time.After(2 * time.Second):
	}

	// A previously-persisted client key + bunker URL (no fresh connect handshake).
	clientSK := nostr.GeneratePrivateKey()
	pool := nostr.NewSimplePool(ctx)
	bunkerURL := "bunker://" + userPub + "?relay=" + url.QueryEscape(wsURL)

	// Split contexts exactly as production does: the response subscription lives on
	// subCtx (session lifetime), only the handshake is bounded by connectCtx.
	subCtx, subCancel := context.WithCancel(context.Background())
	defer subCancel()
	connectCtx, connectCancel := context.WithTimeout(ctx, 10*time.Second)
	bs, err := signer.RestoreBunker(subCtx, connectCtx, clientSK, bunkerURL, userPub, pool)
	if err != nil {
		t.Fatalf("RestoreBunker: %v", err)
	}
	// Regression guard: cancelling the connect context must NOT break the signer.
	// (An earlier version bound the subscription to this ctx, so a restored session
	// went dead the moment the bounded restore context expired.)
	connectCancel()
	if bs.PublicKey() != userPub {
		t.Fatalf("restored PublicKey() = %s, want %s", bs.PublicKey(), userPub)
	}

	ev := &nostr.Event{Kind: 1, CreatedAt: nostr.Now(), Content: "signed after restore", Tags: nostr.Tags{}}
	// Sign on a fresh context AFTER connectCtx was cancelled: the subscription on
	// subCtx must still be alive to carry the bunker's response.
	signCtx, signCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer signCancel()
	if err := bs.SignEvent(signCtx, ev); err != nil {
		t.Fatalf("sign after restore (connect ctx cancelled): %v", err)
	}
	if ok, _ := ev.CheckSignature(); !ok || ev.PubKey != userPub {
		t.Fatal("restored signer produced an invalid signature")
	}
}
