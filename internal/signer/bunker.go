package signer

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip46"
)

// rpcTimeout caps every bunker round-trip (sign, NIP-44 encrypt/decrypt) regardless of the
// caller's context: go-nostr's nip46 RPC has NO internal timeout, it blocks until the
// response arrives or the caller's ctx expires. Several callers pass long-lived contexts (a
// dashboard mutation is bounded only by the ~30-min request timeout), so a stalled bunker
// hung them near-indefinitely. Mirrors the browser bridge's 45s signTimeout, so both remote
// signers fail a dead round-trip on the same clock.
const rpcTimeout = 45 * time.Second

// HandshakeTimeout caps the session-restore GetPublicKey handshake. Restore may run on a
// process-lifetime context, and a bunker that accepts the relay connection but never answers
// would otherwise hang the restore forever. A var so tests can shrink it.
var HandshakeTimeout = 30 * time.Second

// ErrInvalidBunker marks a persisted bunker session that can NEVER connect (malformed URL,
// non-pubkey host): a permanent failure callers may prune, unlike a transient network error
// which they should keep and retry.
var ErrInvalidBunker = errors.New("invalid persisted bunker url")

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
		return nil, ErrInvalidBunker
	}
	target := parsed.Host
	if !nostr.IsValidPublicKey(target) {
		return nil, fmt.Errorf("%w: host %q is not a valid pubkey", ErrInvalidBunker, target)
	}
	relays := parsed.Query()["relay"]
	client := nip46.NewBunker(subCtx, clientSecretHex, target, relays, pool, nil)
	hctx, cancel := context.WithTimeout(connectCtx, HandshakeTimeout)
	defer cancel()
	pk, err := client.GetPublicKey(hctx) // creates a session on the bunker; no connect needed
	if err != nil {
		return nil, err
	}
	return &BunkerSigner{client: client, pubkey: pk}, nil
}

func (b *BunkerSigner) PublicKey() string { return b.pubkey }

// bound caps a bunker round-trip at rpcTimeout (composed with, never extending, the
// caller's own deadline), so no caller can be hung indefinitely by a silent bunker.
func bound(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, rpcTimeout)
}

func (b *BunkerSigner) SignEvent(ctx context.Context, ev *nostr.Event) error {
	ctx, cancel := bound(ctx)
	defer cancel()
	return b.client.SignEvent(ctx, ev)
}

func (b *BunkerSigner) NIP44Encrypt(ctx context.Context, peer, plaintext string) (string, error) {
	ctx, cancel := bound(ctx)
	defer cancel()
	return b.client.NIP44Encrypt(ctx, peer, plaintext)
}

func (b *BunkerSigner) NIP44Decrypt(ctx context.Context, peer, ciphertext string) (string, error) {
	ctx, cancel := bound(ctx)
	defer cancel()
	return b.client.NIP44Decrypt(ctx, peer, ciphertext)
}
