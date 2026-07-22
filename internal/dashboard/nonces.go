package dashboard

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

// nonceTTL bounds how long an issued sign-in / share-grant challenge nonce is valid.
// Comfortably longer than the NIP-98 +/-60s freshness window (the browser signs and
// returns in well under a second), short enough that the outstanding set stays tiny.
const nonceTTL = 2 * time.Minute

// maxNonces hard-caps the outstanding-nonce map so an unauthenticated challenge flood
// (the endpoints issue before sign-in) can't grow it without bound. Way above any real
// concurrent sign-in count; the per-IP sign-in throttle is the first line of defense
// and this is the backstop against a distributed flood.
const maxNonces = 20000

// nonceStore issues single-use, short-TTL nonces for the NIP-98 sign-in and share-grant
// challenges. Without a server-issued nonce, anti-replay would rest only on the +/-60s
// timestamp window, so a captured signed challenge could be replayed to mint a session
// (or grant) for the victim's pubkey. The nonce is echoed in a signed tag and consumed
// (deleted) on verify, so each signed challenge works at most once.
type nonceStore struct {
	mu sync.Mutex
	m  map[string]time.Time // nonce -> expiry
}

func newNonceStore() *nonceStore { return &nonceStore{m: map[string]time.Time{}} }

// issue mints a fresh nonce and records it with a TTL. The common path is O(1): the
// expired-entry sweep runs ONLY when the map reaches the cap (previously it scanned the
// whole map on every call — an O(n)-under-lock amplifier under a flood). If the map is
// still at the cap after sweeping expired entries, it evicts arbitrary entries to make
// room, so memory stays bounded even under a distributed flood (an evicted pending nonce
// just makes that one sign-in retry).
func (n *nonceStore) issue() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	s := hex.EncodeToString(b[:])
	now := time.Now()
	n.mu.Lock()
	if len(n.m) >= maxNonces {
		for k, exp := range n.m {
			if now.After(exp) {
				delete(n.m, k)
			}
		}
		for len(n.m) >= maxNonces {
			for k := range n.m {
				delete(n.m, k)
				break
			}
		}
	}
	n.m[s] = now.Add(nonceTTL)
	n.mu.Unlock()
	return s
}

// consume atomically checks a nonce is known and unexpired and removes it, so it is
// accepted at most once. False for an unknown, already-used, or expired nonce.
func (n *nonceStore) consume(s string) bool {
	if s == "" {
		return false
	}
	n.mu.Lock()
	exp, ok := n.m[s]
	delete(n.m, s)
	n.mu.Unlock()
	return ok && time.Now().Before(exp)
}
