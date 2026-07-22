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

// issue mints a fresh nonce and records it with a TTL, pruning expired entries so the
// map can't grow without bound even if a challenge is never redeemed.
func (n *nonceStore) issue() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	s := hex.EncodeToString(b[:])
	now := time.Now()
	n.mu.Lock()
	for k, exp := range n.m {
		if now.After(exp) {
			delete(n.m, k)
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
