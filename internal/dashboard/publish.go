package dashboard

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/eventvault"
	"hanami/internal/session"
)

// publish signs an event template with the session's signer and publishes it to
// the session's relays, succeeding when at least one relay accepts (mirrors the
// TS publishEvent's Promise.any semantics). It stamps the author and creation
// time, then invalidates the cached view so the change shows on the next render.
func (d *Dashboard) publish(ctx context.Context, sess *session.Session, ev nostr.Event) error {
	if sess == nil || sess.Signer == nil {
		return errors.New("sign in with a bunker to publish")
	}
	if len(sess.Relays) == 0 {
		return errors.New("no relays known for your account, none accepted the change")
	}
	if d.pool == nil {
		return errors.New("relay pool unavailable")
	}
	ev.PubKey = sess.Signer.PublicKey()
	if ev.CreatedAt == 0 {
		// A caller may preset created_at (a drive node fixes it so its pending overlay
		// can match the published version); only stamp one when it hasn't.
		ev.CreatedAt = nostr.Now()
	}
	if err := sess.Signer.SignEvent(ctx, &ev); err != nil {
		return fmt.Errorf("signing failed: %w", err)
	}

	// Capture drive-critical events (the drive key + drive nodes) in the durable
	// vault the moment they're signed, before touching relays, so the drive index
	// and per-file keys survive even a total relay-publish failure or later loss.
	if d.vault != nil && vaultedKind(ev.Kind) {
		if err := d.vault.Put(&ev, eventvault.Local); err != nil {
			log.Printf("eventvault: capture kind %d: %v", ev.Kind, err)
		}
	}

	accepted := 0
	var lastErr error
	for res := range d.pool.PublishMany(ctx, sess.Relays, ev) {
		if res.Error == nil {
			accepted++
		} else {
			lastErr = res.Error
		}
	}
	if accepted == 0 {
		if lastErr != nil {
			return fmt.Errorf("no relay accepted the event: %w", lastErr)
		}
		return errors.New("no relay accepted the event")
	}
	d.invalidateCacheFor(sess.Pubkey)
	return nil
}
