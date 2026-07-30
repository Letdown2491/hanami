// Package blossom is hanami's client-side Blossom I/O: talking BUD to remote
// servers (list, upload, delete, fetch) as a generic client, plus a local
// fast-path that reads blobs straight from the built-in store in-process. It is
// the counterpart to the server half (which uses khatru/blossom); this package
// never imports it, the two only meet over the wire, keeping the client
// honestly generic against any Blossom server. The one shared piece is inbound
// token verification (ParseAuth, TokenServerMismatch): the server surface leans
// on it so both halves agree on what a valid token is.
package blossom

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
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

// ParseAuth verifies an inbound BUD-11 `Authorization: Nostr <base64>` header and
// returns the signed kind-24242 event. It mirrors the reference server's checks
// (khatru's readAuthorization): base64 → kind 24242 → id → signature → unexpired.
// The verb (`t`), blob (`x`), and member checks are the caller's, since they vary
// per endpoint. Returns (nil, nil) when there is no Nostr authorization at all,
// so callers can distinguish "missing" (401) from "invalid" (403).
func ParseAuth(header string) (*nostr.Event, error) {
	if !strings.HasPrefix(header, "Nostr ") {
		return nil, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(header[len("Nostr "):]))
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

// TokenServerMismatch reports whether the token carries a `server` tag naming a
// DIFFERENT server than serviceURL: a token some other Blossom server received
// and is replaying here. hanami's own outbound tokens always carry the target's
// bare hostname (AuthHeader below) and are handed to every server a member
// uses, so a hostile or compromised server in that list could otherwise replay
// a member's signed list/upload/delete tokens against their own hanami. Tokens
// without a `server` tag (some third-party clients) are unaffected. Accepts the
// bare lowercase hostname (BUD-11's form) or a full URL whose hostname matches
// (the compliance suite's form); ports are ignored since serviceURL and the
// public URL can legitimately differ behind a proxy.
func TokenServerMismatch(ev *nostr.Event, serviceURL string) bool {
	our := ""
	if u, err := url.Parse(serviceURL); err == nil {
		our = strings.ToLower(u.Hostname())
	}
	found := false
	for _, t := range ev.Tags {
		if len(t) < 2 || t[0] != "server" {
			continue
		}
		found = true
		v := strings.ToLower(strings.TrimSpace(t[1]))
		if v == our {
			return false
		}
		if u, err := url.Parse(v); err == nil && u.Hostname() == our {
			return false
		}
	}
	return found
}

// AuthHeader builds an `Authorization: Nostr <base64>` header for a Blossom
// action: a kind-24242 event carrying the verb in a `t` tag, a human-readable
// `content`, a 5-minute NIP-40 `expiration`, and the bare-domain `server` tag
// (BUD-11 requires a lowercase domain, not a full URL). upload/get/delete/mirror
// also carry the blob hash in `x`. Ports src/blossom/auth.ts.
//
// Encoding note: BUD-11's text says the token MUST be Base64url without padding,
// but that is ahead of the reference stack, khatru's server (which hanami runs)
// decodes with StdEncoding, and hzrd149's blossom-client-sdk emits StdEncoding.
// Standard base64 is therefore the universally-accepted form; a Base64url token
// is rejected by khatru-based servers. We deliberately match the deployed
// ecosystem over the spec's letter here.
func AuthHeader(ctx context.Context, s signer.Signer, verb, serverURL, sha256 string) (string, error) {
	h, _, err := authHeaderExp(ctx, s, verb, serverURL, sha256, 300)
	return h, err
}

// authHeaderExp is AuthHeader with a caller-set expiry (seconds), also returning the
// token's expiration so a cache can decide when to re-sign.
func authHeaderExp(ctx context.Context, s signer.Signer, verb, serverURL, sha256 string, ttlSec int64) (string, nostr.Timestamp, error) {
	u, err := url.Parse(serverURL)
	if err != nil {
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
			{"server", strings.ToLower(u.Hostname())},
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
	host := strings.ToLower(hostOf(serverURL))
	key := s.PublicKey() + "|" + host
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

// hostOf returns a URL's lowercase hostname (empty on a parse error).
func hostOf(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return p.Hostname()
}
