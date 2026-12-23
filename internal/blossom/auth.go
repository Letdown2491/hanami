// Package blossom is hanami's client-side Blossom I/O: talking BUD to remote
// servers (list, upload, delete, fetch) as a generic client, plus a local
// fast-path that reads blobs straight from the built-in store in-process. It is
// the counterpart to the server half (which uses khatru/blossom); this package
// never imports it, the two only meet over the wire, keeping the client
// honestly generic against any Blossom server. The one shared piece is inbound
// token verification (ParseAuth, TokenServerMismatch, TokenCoversBlob): the server
// surface leans on it so both halves agree on what a valid token is.
package blossom

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/signer"
)

const blossomAuthKind = 24242

// listAuthTTL is how long a signed /list token stays valid, and thus how long it's
// reused from the cache before the signer is asked again. Longer than the default token
// life so a slow bunker isn't re-hit for a list token on every render (a render/hydrate
// happens every ~30s); still bounded, and list is a read-only scope, so a longer-lived
// token is low-risk. Uploads/deletes keep the short default and are never cached.
const listAuthTTLSec = 15 * 60

// authContent is the human-readable purpose string BUD-11 requires per verb.
var authContent = map[string]string{
	"get":    "Retrieve blob",
	"upload": "Upload blob",
	"list":   "List blobs",
	"delete": "Delete blob",
	"media":  "Optimize media",
}

// tokenAlphabet maps the URL-safe base64 alphabet onto the standard one.
var tokenAlphabet = strings.NewReplacer("-", "+", "_", "/")

// decodeToken decodes an inbound token in either form clients send: Base64url
// without padding (what BUD-11 requires) or standard base64 (what much of the
// deployed ecosystem sends). Padding is optional in both.
func decodeToken(tok string) ([]byte, error) {
	tok = strings.TrimRight(strings.TrimSpace(tok), "=")
	return base64.RawStdEncoding.DecodeString(tokenAlphabet.Replace(tok))
}

// StandardAuthHeader re-encodes a `Nostr <base64>` header as standard base64,
// the only form khatru decodes, for requests handed through to it. Anything that
// isn't a decodable Nostr token is returned unchanged for khatru to judge.
func StandardAuthHeader(header string) string {
	if !strings.HasPrefix(header, "Nostr ") {
		return header
	}
	raw, err := decodeToken(header[len("Nostr "):])
	if err != nil {
		return header
	}
	return "Nostr " + base64.StdEncoding.EncodeToString(raw)
}

// maxClockSkew is how many seconds ahead of ours a token's created_at may be.
const maxClockSkew = 300

// ParseAuth verifies an inbound BUD-11 `Authorization: Nostr <base64>` header and
// returns the signed kind-24242 event. It mirrors the reference server's checks
// (khatru's readAuthorization), except that it takes either base64 form (see
// decodeToken): base64 → kind 24242 → id → signature → unexpired.
// The verb (`t`), blob (`x`), and member checks are the caller's, since they vary
// per endpoint. Returns (nil, nil) when there is no Nostr authorization at all,
// so callers can tell "missing" from "invalid" (both 401 on hanami's wire surface).
func ParseAuth(header string) (*nostr.Event, error) {
	if !strings.HasPrefix(header, "Nostr ") {
		return nil, nil
	}
	raw, err := decodeToken(header[len("Nostr "):])
	if err != nil {
		return nil, fmt.Errorf("authorization is not valid base64")
	}
	var ev nostr.Event
	if err := json.Unmarshal(raw, &ev); err != nil {
		return nil, fmt.Errorf("authorization is not a valid event")
	}
	if ev.Kind != blossomAuthKind || !ev.CheckID() {
		return nil, fmt.Errorf("authorization is not a valid kind-24242 event")
	}
	if ok, _ := ev.CheckSignature(); !ok {
		return nil, fmt.Errorf("authorization signature is invalid")
	}
	// BUD-11 wants created_at in the past; allow for a signer whose clock runs ahead.
	if ev.CreatedAt > nostr.Now()+maxClockSkew {
		return nil, fmt.Errorf("authorization is dated in the future; check the signer's clock")
	}
	exp := ev.Tags.Find("expiration")
	if len(exp) < 2 {
		return nil, fmt.Errorf("authorization is missing an expiration tag")
	}
	sec, _ := strconv.ParseInt(exp[1], 10, 64)
	if nostr.Timestamp(sec) < nostr.Now() {
		return nil, fmt.Errorf("authorization has expired")
	}
	return &ev, nil
}

// TokenServerMismatch reports whether the token carries a `server` tag that
// isOurs rejects: a token some other Blossom server received and is replaying
// here. hanami's own outbound tokens carry the target's bare hostname
// (AuthHeader below) and are handed to every server a member uses, so a hostile
// or compromised server in that list could otherwise replay a member's signed
// list/upload/delete tokens against their own hanami.
//
// isOurs receives an already-normalized bare hostname and answers the ONLY
// question that matters here: does this name identify this instance? It is a
// predicate rather than a list because the answer isn't purely static (an IP
// literal has to be checked against the machine's own addresses), and because
// getting it wrong in the permissive direction silently voids this whole check.
// In particular it must NOT be derived from Host-header admission policy, which
// allows names for reasons unrelated to identity. See config.IsOwnName.
//
// Tokens with no `server` tag at all (some third-party clients) are unaffected:
// there is no audience to contradict. A token naming several servers is
// authorized for each, so any match accepts; tags are inside the signed event,
// so an attacker can't add one.
func TokenServerMismatch(ev *nostr.Event, isOurs func(host string) bool) bool {
	found := false
	for _, t := range ev.Tags {
		if len(t) < 2 || t[0] != "server" {
			continue
		}
		found = true
		if n := normalizeHost(t[1]); n != "" && isOurs(n) {
			return false
		}
	}
	return found
}

// TokenCoversBlob reports whether the token commits to this exact blob: BUD-11
// requires at least one matching `x` tag on every endpoint that writes or deletes
// one. Without the check a token signed for one blob authorizes any other until it
// expires, so whoever obtains it can spend the member's quota.
func TokenCoversBlob(ev *nostr.Event, sha string) bool {
	return ev.Tags.FindWithValue("x", sha) != nil
}

// normalizeHost reduces a bare hostname, a host:port, or a full URL to a
// comparable lowercase hostname, so a token's `server` tag (BUD-11 wants the
// bare domain; the compliance suite sends a full URL) can be matched against a
// request Host or a configured service_url.
func normalizeHost(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		return u.Hostname()
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	return strings.Trim(strings.TrimSuffix(s, "."), "[]")
}

// AuthHeader builds an `Authorization: Nostr <base64>` header for a Blossom
// action: a kind-24242 event carrying the verb in a `t` tag, a human-readable
// `content`, a 5-minute NIP-40 `expiration`, and the bare-domain `server` tag
// (BUD-11 requires a lowercase domain, not a full URL). upload/get/delete/mirror
// also carry the blob hash in `x`. Ports src/blossom/auth.ts.
//
// Encoding note: BUD-11's text says the token MUST be Base64url without padding,
// but that is ahead of the reference stack: khatru's server decodes with
// StdEncoding, and hzrd149's blossom-client-sdk emits StdEncoding.
// Standard base64 is therefore the most widely accepted form; a Base64url token
// is rejected by plain khatru servers. We deliberately match the deployed
// ecosystem over the spec's letter when SENDING. Inbound tokens are accepted in
// both forms (decodeToken).
func AuthHeader(ctx context.Context, s signer.Signer, verb, serverURL, sha256 string) (string, error) {
	h, _, err := authHeaderExp(ctx, s, verb, serverURL, sha256, 300)
	return h, err
}

// authHeaderExp is AuthHeader with a caller-set expiry (seconds), also returning the
// token's expiration so a cache can decide when to re-sign.
func authHeaderExp(ctx context.Context, s signer.Signer, verb, serverURL, sha256 string, ttlSec int64) (string, nostr.Timestamp, error) {
	if _, err := url.Parse(serverURL); err != nil {
		return "", 0, err
	}
	content := authContent[verb]
	if content == "" {
		content = "Blossom " + verb
	}
	now := nostr.Now()
	exp := nostr.Timestamp(int64(now) + ttlSec)
	ev := &nostr.Event{
		Kind:      blossomAuthKind,
		CreatedAt: now,
		Content:   content,
		Tags: nostr.Tags{
			{"t", verb},
			{"expiration", strconv.FormatInt(int64(exp), 10)},
			// normalizeHost, the same reduction the receiving side applies, so the
			// round trip is symmetric (it also strips a trailing dot, which
			// u.Hostname() keeps).
			{"server", normalizeHost(serverURL)},
		},
	}
	if sha256 != "" {
		ev.Tags = append(ev.Tags, nostr.Tag{"x", sha256})
	}
	if err := s.SignEvent(ctx, ev); err != nil {
		return "", 0, err
	}
	j, err := json.Marshal(ev)
	if err != nil {
		return "", 0, err
	}
	return "Nostr " + base64.StdEncoding.EncodeToString(j), exp, nil
}

// The signed /list token cache. Keyed by signer pubkey + server host, so no cross-user
// reuse; each entry self-expires with its token. This is the fix for the slow-bunker
// render: without it, every render re-signs a list token per server through the bunker.
type cachedAuth struct {
	header  string
	expires nostr.Timestamp
}

var (
	listAuthMu    sync.Mutex
	listAuthCache = map[string]cachedAuth{}
)

// ListAuthHeader returns a BUD-11 list token for (signer, server), reusing a cached one
// until shortly before it expires so a slow signer (a bunker) isn't asked to re-sign on
// every render. A signing failure is not cached. Safe for concurrent use.
func ListAuthHeader(ctx context.Context, s signer.Signer, serverURL string) (string, error) {
	if s == nil {
		return "", nil
	}
	// normalizeHost, not a bare url.Parse: a scheme-less server URL parses with an
	// EMPTY Hostname, which collapsed every such server to the cache key
	// "<pubkey>|" and could hand a token signed for one server to another (which
	// then rejects it as a foreign audience).
	key := s.PublicKey() + "|" + normalizeHost(serverURL)
	now := nostr.Now()

	listAuthMu.Lock()
	if c, ok := listAuthCache[key]; ok && c.expires > now+30 { // 30s margin before expiry
		listAuthMu.Unlock()
		return c.header, nil
	}
	listAuthMu.Unlock()

	header, exp, err := authHeaderExp(ctx, s, "list", serverURL, "", listAuthTTLSec)
	if err != nil {
		return "", err
	}
	listAuthMu.Lock()
	// Opportunistically drop expired entries so the map can't grow unbounded over a long
	// process life (it's small anyway: users x servers).
	for k, c := range listAuthCache {
		if c.expires <= now {
			delete(listAuthCache, k)
		}
	}
	listAuthCache[key] = cachedAuth{header: header, expires: exp}
	listAuthMu.Unlock()
	return header, nil
}
