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

	// Publish to every relay but return the instant one accepts (Promise.any): the
	// PublishMany channel only closes after the SLOWEST relay settles, so ranging it
	// to completion would add a silent relay's full OK-wait (~7s) to every mutation on
	// the request goroutine. Instead a single drain goroutine consumes the channel on a
	// DETACHED, bounded context (so the remaining relays still receive the event after
	// the handler returns), signalling the first accept or, if all fail, the final error.
	pubCtx, cancel := context.WithTimeout(context.Background(), publishTimeout)
	results := d.pool.PublishMany(pubCtx, sess.Relays, ev)
	outcome := make(chan error, 1) // buffered: exactly one send (first accept OR all-failed)
	go func() {
		defer cancel()
		accepted := false
		var lastErr error
		for res := range results {
			if res.Error == nil {
				if !accepted {
					accepted = true
					outcome <- nil // first accept: unblock the handler, keep draining the rest
				}
			} else {
				lastErr = res.Error
			}
		}
		if !accepted {
			if lastErr != nil {
				outcome <- fmt.Errorf("no relay accepted the event: %w", lastErr)
			} else {
				outcome <- errors.New("no relay accepted the event")
			}
		}
	}()
	if err := <-outcome; err != nil {
		return err
	}
	d.invalidateCacheFor(sess.Pubkey)
	return nil
}
