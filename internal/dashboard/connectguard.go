package dashboard

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/netguard"
	"hanami/internal/signer"
)

// ipThrottle bounds how often a single client IP may hit the unauthenticated
// sign-in endpoints. /connect dials a caller-supplied bunker relay, and /nip07
// issues a server nonce, both BEFORE a session exists, so without a limit either
// can be driven (outbound-dial/port-scan engine, or nonce-map flood). Best-effort,
// in-memory, fixed-window per IP; shared across all sign-in endpoints.
type ipThrottle struct {
	mu     sync.Mutex
	hits   map[string][]time.Time
	limit  int
	window time.Duration
}

func newIPThrottle(limit int, window time.Duration) *ipThrottle {
	return &ipThrottle{hits: map[string][]time.Time{}, limit: limit, window: window}
}

// allow records an attempt from ip and reports whether it is within the limit.
// It prunes timestamps older than the window (and drops emptied IPs) as it goes,
// so the map stays bounded to recently-active clients.
func (c *ipThrottle) allow(ip string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	cutoff := now.Add(-c.window)
	for k, ts := range c.hits {
		kept := ts[:0]
		for _, t := range ts {
			if t.After(cutoff) {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			delete(c.hits, k)
		} else {
			c.hits[k] = kept
		}
	}
	if len(c.hits[ip]) >= c.limit {
		return false
	}
	c.hits[ip] = append(c.hits[ip], now)
	return true
}

// clientIP is the best-effort remote address for throttling: the proxy-supplied
// X-Forwarded-For head only when the immediate peer is a trusted proxy (so a
// direct client can't spoof it), otherwise the socket's own address.
func (d *Dashboard) clientIP(r *http.Request) string {
	if d.trustsProxy(r.RemoteAddr) {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			if i := strings.IndexByte(xff, ','); i >= 0 {
				xff = xff[:i]
			}
			if ip := strings.TrimSpace(xff); ip != "" {
				return ip
			}
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// logUnprovenSignIn records a sign-in refused because the signer could not prove
// the user key it reported. It gets a line of its own because it is the only
// connect failure that is not ambient noise: on a multi-member instance this is
// what one member attempting to claim another's identity looks like, and without
// it the owner has no signal that it happened.
//
// It logs the URI's HOST, never the URI. The host is the signer pubkey the caller
// declared, which is the useful half (on a member instance it names who tried),
// while the full URI can carry a connect `secret=`.
func (d *Dashboard) logUnprovenSignIn(r *http.Request, id string) {
	host := "an unparseable uri"
	if u, err := url.Parse(id); err == nil && nostr.IsValidPublicKey(u.Host) {
		host = u.Host[:12] + "…"
	}
	log.Printf("sign-in REFUSED from %s: signer %s could not prove the user key it reported",
		d.clientIP(r), host)
}

// preflightBunker validates a bunker:// URI before any relay is dialed. It closes
// the pre-auth SSRF: /connect dials the URI's relay before the membership check,
// so an unauthenticated caller could point it at an internal host as a blind
// port-scan oracle. Two gates, before ConnectBunker runs:
//
//   - the signer pubkey the URI declares must be a member (skipped only during
//     first-run onboarding, when no members exist yet), so an arbitrary key can't
//     drive an outbound dial. This gate is about the DIAL, not about identity: a
//     member passing it can still name any user pubkey afterwards, which is why
//     the key a signer reports is proven separately (signer.proveIdentity) rather
//     than merely re-checked against the member list.
//   - on a PUBLIC instance, each declared relay must pass the public-only SSRF
//     policy, so sign-in can't be aimed at an internal ws:// endpoint. A
//     self-host skips this (loopback/LAN relays are legitimate there, and a
//     fail-closed DNS screen must not block a self-hoster's sign-in when their
//     resolver is briefly flaky) and relies on the membership gate.
//
// maxBunkerRelays caps the outbound dials one sign-in attempt can drive.
const maxBunkerRelays = 5

// Anything that is not a bunker:// URI is refused outright by the caller, so this
// gate is never the last line of defence for another id shape.
func (d *Dashboard) preflightBunker(id string) error {
	if !strings.HasPrefix(id, "bunker://") {
		return nil
	}
	u, err := url.Parse(id)
	if err != nil {
		return fmt.Errorf("that doesn't look like a valid bunker:// URI")
	}
	// Same reader the connect and restore paths use, so the security gate can't
	// drift from them on which part of the URI is the pubkey and which query key
	// names the relays.
	target, relays, _, perr := signer.BunkerParams(u)
	if perr != nil {
		// Unconditional: a non-pubkey host is never a valid bunker URI, and bailing
		// here (rather than only when members exist) keeps the relay screen below
		// from being skipped because the parse handed back no relays.
		return fmt.Errorf("that doesn't look like a valid bunker:// URI")
	}
	if d.cfg.MemberCount() > 0 && !d.cfg.IsMember(target) {
		return fmt.Errorf("that key isn't a member of this instance")
	}
	// Each relay in the URI becomes an outbound dial, and the URI is caller-supplied,
	// so an unbounded list is an amplifier: one request could dial a chosen victim
	// dozens of times. Real signers advertise one or two.
	if len(relays) > maxBunkerRelays {
		return fmt.Errorf("that bunker URI lists too many relays")
	}
	if !d.cfg.RestrictServersToPublic {
		return nil // self-host: local relays allowed; membership gate is the control
	}
	for _, relay := range relays {
		if err := netguard.ScreenURL(relay, false); err != nil {
			return fmt.Errorf("that signer's relay isn't reachable from here")
		}
	}
	return nil
}
