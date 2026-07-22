package signer

import (
	"context"
	"fmt"
	"net/url"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip46"
)

// BunkerSigner signs via a remote NIP-46 bunker. hanami holds only an ephemeral
// client key and relays signing / NIP-44 requests to the user's bunker, which
// holds the nsec, the keyless path central to hanami's identity (the same
// stance as torii: "never holds your key"). It satisfies Signer, so the rest of
// the client is oblivious to whether it's talking to a local key or a bunker.
//
// KNOWN ISSUE (go-nostr v0.52.3, its latest): the underlying nip46.BunkerClient
// has a send-on-closed-channel race in its own listener goroutine, its request
// path does listeners.Delete(id)+close(respWaiter) in a defer while the goroutine
// is doing a blocking `dispatcher <- resp` (nip46/client.go:150-151, 261-262). So
// a NIP-46 response that arrives after the request gave up (a timed-out sign, or a
// logout mid-request) can panic the process. Small timing window; not a hanami bug
// and unfixable from here without forking go-nostr. Decision (2026-07-22): document
// + monitor, no fork; the live e2e tests are gated behind HANAMI_BUNKER_E2E=1 so it
// can't flake CI. Revisit if a go-nostr release fixes the listener lifecycle, or if
// it starts biting real bunker users (then vendor-patch via a replace directive).
type BunkerSigner struct {
	client *nip46.BunkerClient
	pubkey string
}

// ConnectBunker establishes a NIP-46 session. clientSecretHex is an ephemeral
// client key (generate a fresh one per session and persist it to reconnect
// without re-approval); bunkerURL is a bunker:// URI (or a NIP-05 address). The
// pool carries the encrypted RPC traffic over the bunker's relays.
func ConnectBunker(ctx context.Context, clientSecretHex, bunkerURL string, pool *nostr.SimplePool) (*BunkerSigner, error) {
	client, err := nip46.ConnectBunker(ctx, clientSecretHex, bunkerURL, pool, nil)
	if err != nil {
		return nil, err
	}
	pk, err := client.GetPublicKey(ctx)
	if err != nil {
		return nil, err
	}
	return &BunkerSigner{client: client, pubkey: pk}, nil
}

// RestoreBunker rebuilds a signer from a persisted session WITHOUT re-sending
// the NIP-46 `connect` request (no re-approval). The bunker still recognises the
// stored client key, so signing works immediately, mirroring the TS
// restoreBunker. Used on daemon startup so a restart keeps the user signed in.
// subCtx bounds the response-listener subscription (must live as long as the
// signer, so pass a process/session-lifetime context, cancelled on disconnect);
// connectCtx bounds only the GetPublicKey handshake (so an unreachable bunker at
// startup can't hang boot). Binding the subscription to a bounded ctx (as an
// earlier version did) killed the listener when that ctx expired, leaving the
// restored session unable to sign.
func RestoreBunker(subCtx, connectCtx context.Context, clientSecretHex, bunkerURL string, pool *nostr.SimplePool) (*BunkerSigner, error) {
	parsed, err := url.Parse(bunkerURL)
	if err != nil {
		// Don't wrap the raw URL: a url.Error embeds it, and a bunker:// URI can carry
		// a connect `secret=`, which would then land in the server log verbatim.
		return nil, fmt.Errorf("invalid persisted bunker url")
	}
	target := parsed.Host
	if !nostr.IsValidPublicKey(target) {
		return nil, fmt.Errorf("bunker url host %q is not a valid pubkey", target)
	}
	relays := parsed.Query()["relay"]
	client := nip46.NewBunker(subCtx, clientSecretHex, target, relays, pool, nil)
	pk, err := client.GetPublicKey(connectCtx) // creates a session on the bunker; no connect needed
	if err != nil {
		return nil, err
	}
	return &BunkerSigner{client: client, pubkey: pk}, nil
}

func (b *BunkerSigner) PublicKey() string { return b.pubkey }

func (b *BunkerSigner) SignEvent(ctx context.Context, ev *nostr.Event) error {
	return b.client.SignEvent(ctx, ev)
}

func (b *BunkerSigner) NIP44Encrypt(ctx context.Context, peer, plaintext string) (string, error) {
	return b.client.NIP44Encrypt(ctx, peer, plaintext)
}

func (b *BunkerSigner) NIP44Decrypt(ctx context.Context, peer, ciphertext string) (string, error) {
	return b.client.NIP44Decrypt(ctx, peer, ciphertext)
}
