package dashboard

import (
	"context"
	"time"

	"hanami/internal/appdata"
	"hanami/internal/session"

	"github.com/nbd-wtf/go-nostr"
)

// appdataCrypto binds a session's signer to the appdata store's injected crypto:
// NIP-44 to the user themselves (peer == own pubkey). Both are nil for a
// signer-less (read-only) session, so appdata.Event/Parse refuse rather than
// touch plaintext. The ctx bounds each signer call (a bunker round-trip).
func (d *Dashboard) appdataCrypto(ctx context.Context, sess *session.Session) (appdata.EncryptFunc, appdata.DecryptFunc) {
	if sess == nil || sess.Signer == nil {
		return nil, nil
	}
	sgn, self := sess.Signer, sess.Pubkey
	enc := func(pt string) (string, error) { return sgn.NIP44Encrypt(ctx, self, pt) }
	dec := func(ct string) (string, error) { return sgn.NIP44Decrypt(ctx, self, ct) }
	return enc, dec
}

// fetchAppData loads the user's app-data events (NIP-78 kind:30078) for the given
// namespaces in one relay round-trip, returning the newest event per namespace
// (keyed by its d tag). Guarded so tests (nil pool) and relay-less sessions get an
// empty map. Content stays encrypted; callers decrypt via appdata.Parse.
func (d *Dashboard) fetchAppData(ctx context.Context, relays []string, pubkey string, namespaces ...string) map[string]*nostr.Event {
	if d.appdataFetch != nil {
		return d.appdataFetch(ctx, relays, pubkey, namespaces...)
	}
	out := map[string]*nostr.Event{}
	if d.pool == nil || len(relays) == 0 || len(namespaces) == 0 {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	filter := nostr.Filter{
		Kinds:   []int{appdata.Kind},
		Authors: []string{pubkey},
		Tags:    nostr.TagMap{"d": namespaces},
	}
	d.pool.FetchManyReplaceable(ctx, relays, filter).Range(func(_ nostr.ReplaceableKey, ev *nostr.Event) bool {
		if ev == nil {
			return true
		}
		ns := ev.Tags.GetD()
		if cur, ok := out[ns]; !ok || ev.CreatedAt > cur.CreatedAt {
			out[ns] = ev
		}
		return true
	})
	return out
}
