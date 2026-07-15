// Package nostrfetch holds shared helpers for reading events from relays.
package nostrfetch

import (
	"context"

	"github.com/nbd-wtf/go-nostr"
)

// NewestReplaceable fetches a replaceable event from all relays and returns the
// one with the highest created_at (NIP-01/NIP-16 newest-wins), instead of
// whichever relay answers first (which can be a superseded version). This matters
// wherever a stale copy winning would be wrong, e.g. a relay/server list, or the
// private-list rewrite path where an old version could resurrect deleted or drop
// recently-added entries. Callers pass a bounded ctx; FetchManyReplaceable returns
// once reachable relays EOSE, so only unreachable ones cost the full window.
func NewestReplaceable(ctx context.Context, pool *nostr.SimplePool, relays []string, filter nostr.Filter) *nostr.Event {
	var newest *nostr.Event
	pool.FetchManyReplaceable(ctx, relays, filter).Range(func(_ nostr.ReplaceableKey, ev *nostr.Event) bool {
		if ev != nil && (newest == nil || ev.CreatedAt > newest.CreatedAt) {
			newest = ev
		}
		return true
	})
	return newest
}
