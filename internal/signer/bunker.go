// Package signer holds hanami's signing backends: a local key, a NIP-46 bunker,
// and (in internal/browsersign) a NIP-07 browser bridge.
//
// The bunker path wraps go-nostr's nip46 client rather than forking it, and
// diverges from it only where the library cannot express what NIP-46 requires or
// what hanami must bound. Each divergence says why, in place:
//   - every RPC is deadline-bounded (rpcTimeout), because nip46's has no timeout;
//   - ConnectBunker issues `connect` itself, because nip46.ConnectBunker sends no
//     client metadata and offers no way to add it;
//   - RestoreBunker skips `connect` entirely, so a restart doesn't re-prompt;
//   - Logout is ordered around a documented listener race in the library;
//   - ClosePool exists because cancelling a pool does not close its sockets.
//
// Anything else should go through go-nostr unchanged.
package signer

import (
	"context"
	"encoding/json"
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

// ErrInvalidBunker marks a bunker URL that can NEVER connect (malformed URL,
// non-pubkey host), as opposed to a transient network error worth retrying. It is
// returned from the live connect AND from a persisted restore; restore callers
// treat it as permanent and prune, which is why it must never be used for a
// failure that might succeed later.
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
// Logout is deliberately ordered to keep clear of this trigger; see Logout.
type BunkerSigner struct {
	client *nip46.BunkerClient
	pubkey string
}

// BunkerParams reads the NIP-46 connection parameters out of an already-parsed
// bunker:// URI: the remote signer's pubkey (the host), its relays, and the
// one-shot connect secret. Shared by the sign-in preflight, ConnectBunker, and
// RestoreBunker so those three cannot drift on what a valid token looks like.
//
// Errors never quote the URL. A url.Error embeds it verbatim and a bunker:// token
// can carry `secret=`, which would then land in a log.
func BunkerParams(parsed *url.URL) (target string, relays []string, secret string, err error) {
	if parsed == nil {
		return "", nil, "", ErrInvalidBunker
	}
	target = parsed.Host
	if !nostr.IsValidPublicKey(target) {
		return "", nil, "", fmt.Errorf("%w: host %q is not a valid pubkey", ErrInvalidBunker, target)
	}
	q := parsed.Query()
	return target, q["relay"], q.Get("secret"), nil
}

// ClientMetadata is NIP-46's `optional_client_metadata`: what a signer shows the
// user when labelling this connection. A `bunker://` token carries nothing
// identifying the client, so without this a signer can only display the raw
// client pubkey. The spec is explicit that this is a display hint, unauthenticated
// and never a basis for authorization, so nothing here is a security claim.
type ClientMetadata struct {
	Name  string `json:"name,omitempty"`
	URL   string `json:"url,omitempty"`
	Image string `json:"image,omitempty"`
}

func (c ClientMetadata) json() string {
	if c.Name == "" && c.URL == "" && c.Image == "" {
		return ""
	}
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return string(b)
}

// ConnectBunker establishes a NIP-46 session. clientSecretHex is an ephemeral
// client key (generate a fresh one per session and persist it to reconnect
// without re-approval); bunkerURL is a bunker:// URI (or a NIP-05 address). The
// pool carries the encrypted RPC traffic over the bunker's relays. meta is sent
// with the `connect` request so the user's signer can name this client.
//
// We issue `connect` ourselves rather than using nip46.ConnectBunker, which
// sends only [pubkey, secret] and gives no way to pass metadata.
func ConnectBunker(ctx context.Context, clientSecretHex, bunkerURL string, pool *nostr.SimplePool, meta ClientMetadata) (*BunkerSigner, error) {
	// ONLY bunker:// is accepted, and that is a security property, not a
	// convenience. A bunker:// URI names the remote signer's pubkey in its host,
	// and every NIP-46 request is NIP-44-encrypted to that key, so completing the
	// handshake PROVES the far end holds it. That is what lets the caller's URI be
	// checked against the member list before anything is dialed.
	//
	// A NIP-05 address (user@example.com), which older NIP-46 allowed here, has no
	// such binding: the well-known document is served by whoever owns the domain,
	// and the session identity would then come from a `get_public_key` reply that
	// the same party writes. Anyone could claim to be any member, including the
	// owner. NIP-46 has since removed nip05 login; hanami refuses it.
	parsed, err := url.Parse(bunkerURL)
	if err != nil || parsed.Scheme != "bunker" {
		return nil, fmt.Errorf("%w: only bunker:// URIs are accepted", ErrInvalidBunker)
	}
	target, relays, secret, err := BunkerParams(parsed)
	if err != nil {
		return nil, err
	}
	client := nip46.NewBunker(ctx, clientSecretHex, target, relays, pool, nil)
	// Bound the handshake here rather than trusting the caller's deadline, as
	// RestoreBunker does, so an unresponsive bunker fails on this package's clock.
	// (The NIP-05 branch above is bounded by the caller instead; go-nostr owns it.)
	hctx, cancel := context.WithTimeout(ctx, HandshakeTimeout)
	defer cancel()
	if _, err := client.RPC(hctx, "connect", connectParams(target, secret, meta)); err != nil {
		return nil, err
	}
	pk, err := client.GetPublicKey(hctx)
	if err != nil {
		return nil, err
	}
	return &BunkerSigner{client: client, pubkey: pk}, nil
}

// connectParams builds NIP-46's positional `connect` params (NIP-46, "Client
// metadata"):
// [remote-signer-pubkey, secret, requested_perms, client_metadata].
// Metadata must land in the FOURTH slot, so an empty permissions string holds the
// third; putting metadata third would have a signer read it as a permission
// request. hanami requests no permissions up front.
func connectParams(target, secret string, meta ClientMetadata) []string {
	params := []string{target, secret}
	if j := meta.json(); j != "" {
		params = append(params, "", j)
	}
	return params
}

// ClosePool shuts a relay pool down completely. BOTH steps are required, which is
// the whole reason this helper exists: SimplePool.Close only cancels the pool's own
// context (go-nostr pool.go), while EnsureRelay builds every relay on
// context.Background(), so each websocket stays up until Relay.Close is called.
// Cancelling the pool alone silently leaks a socket, a reader and writer goroutine,
// and a 29s keepalive ticker, for the life of the process.
//
// The sweep runs twice: a relay that finished dialing during the first pass is
// stored after it and would otherwise be missed. Relay.Close is idempotent, so the
// second sweep costs nothing when there is nothing left to close.
func ClosePool(p *nostr.SimplePool, reason string) {
	if p == nil {
		return
	}
	sweep := func() {
		p.Relays.Range(func(_ string, r *nostr.Relay) bool {
			if r != nil { // EnsureRelay's own nil check implies a nil can be stored
				_ = r.Close()
			}
			return true
		})
	}
	p.Close(reason)
	sweep()
	time.AfterFunc(2*time.Second, sweep)
}

// logoutTimeout is what ENDS the courtesy logout. Because the caller cancels the
// response subscription first (see Logout), the ack can never arrive, so this
// deadline is the FLAT cost of every sign-out, not a failure bound. The publish
// either lands in a few hundred ms or not at all, so a second is plenty and keeps
// the goroutine short-lived.
const logoutTimeout = time.Second

// LogoutSigner is the optional NIP-46 "Ending a session" capability. Only a
// bunker has an approval to release, so it is asserted for rather than added to
// Signer, which a local key and the browser bridge would have to no-op.
type LogoutSigner interface{ Logout(ctx context.Context) }

// Compile-time proof that the assertion in internal/session still matches: rename
// or re-sign Logout and this fails here, instead of silently making sign-out stop
// telling the bunker.
var _ LogoutSigner = (*BunkerSigner)(nil)

// Logout tells the bunker this client is done, so it can drop the session rather
// than keep an approval alive for a client that will never call again (NIP-46
// "Ending a session"). Best-effort by design: the spec says a signer must not
// rely on it arriving, and the caller drops the local client key either way.
//
// The caller is expected to have already cancelled the response subscription, so
// the ack cannot come back and this always runs to the deadline. That is
// deliberate: with no listener alive, a late response cannot hit the
// send-on-closed-channel race documented on BunkerSigner, which names a logout
// mid-request as one of its triggers. We give up the confirmation to avoid the
// panic. The request itself is still published, which is the part that matters.
//
// It returns nothing on purpose. The underlying RPC always ends in a deadline
// error here even when the bunker received the logout, so an error would be a
// trap: a caller logging or retrying on it would react to every clean sign-out.
func (b *BunkerSigner) Logout(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, logoutTimeout)
	defer cancel()
	_, _ = b.client.RPC(ctx, "logout", []string{})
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
	target, relays, _, err := BunkerParams(parsed) // no secret: a restore never re-connects
	if err != nil {
		return nil, err
	}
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
