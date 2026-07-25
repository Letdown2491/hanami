package dashboard

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/eventvault"
	"hanami/internal/session"
)

// signAndVault is the SYNCHRONOUS half of publishing: it stamps and signs the event, then
// captures the drive-critical ones (drive key + drive nodes) in the durable eventvault, the
// local system-of-record, before any relay is touched. After it returns nil the change is
// durable locally and will be reseeded to relays even if the relay push never lands. A vault
// write error is logged, not fatal (the relay copy still carries it); a signing error IS
// returned, since without a signature there is nothing to vault or publish.
func (d *Dashboard) signAndVault(ctx context.Context, sess *session.Session, ev *nostr.Event) error {
	if sess == nil || sess.Signer == nil {
		return errors.New("sign in with a signer to publish")
	}
	ev.PubKey = sess.Signer.PublicKey()
	if ev.CreatedAt == 0 {
		// A caller may preset created_at (a drive node fixes it so its pending overlay
		// can match the published version); only stamp one when it hasn't.
		ev.CreatedAt = nostr.Now()
	}
	if err := sess.Signer.SignEvent(ctx, ev); err != nil {
		return fmt.Errorf("signing failed: %w", err)
	}
	if d.vault != nil && vaultedKind(ev.Kind) {
		if err := d.vault.Put(ev, eventvault.Local); err != nil {
			log.Printf("eventvault: capture kind %d: %v", ev.Kind, err)
		}
	}
	return nil
}

// pushToRelays sends an already-signed event to the session's relays, returning the instant
// one accepts (Promise.any). The PublishMany channel only closes after the SLOWEST relay
// settles, so ranging it to completion would add a silent relay's full OK-wait (~7s) to every
// call; instead a single drain goroutine consumes the channel on a DETACHED, bounded context
// (so the remaining relays still receive the event after this returns), signalling the first
// accept or, if all fail, the final error.
func (d *Dashboard) pushToRelays(sess *session.Session, ev nostr.Event) error {
	if d.pool == nil {
		return errors.New("relay pool unavailable")
	}
	if len(sess.Relays) == 0 {
		return errors.New("no relays known for your account, none accepted the change")
	}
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
					outcome <- nil // first accept: unblock the caller, keep draining the rest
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
	return <-outcome
}

// publish signs + vaults an event and pushes it to relays, succeeding when at least one relay
// accepts, then invalidates the cached view. It BLOCKS on the relay accept, so use it for
// one-off, user-confirmed writes (the server/relay lists, the drive-key creation) where an
// inline failure matters. Drive-node mutations use publishVaultedAsync instead, so a move /
// adopt / rename doesn't wait on a relay round-trip per node.
func (d *Dashboard) publish(ctx context.Context, sess *session.Session, ev nostr.Event) error {
	if err := d.signAndVault(ctx, sess, &ev); err != nil {
		return err
	}
	if err := d.pushToRelays(sess, ev); err != nil {
		return err
	}
	d.invalidateCacheFor(sess.Pubkey)
	return nil
}

// retryLinear runs op up to attempts times with linear backoff (attempt x unit) between
// tries, aborting when ctx is done. The post-op ctx.Err() check distinguishes "op failed
// because the context died" (stop) from "op failed, retry". Shared by the sign-side and
// relay-side retries below so their semantics can't drift apart.
func retryLinear(ctx context.Context, attempts int, unit time.Duration, op func() error) error {
	var err error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt) * unit):
			}
		}
		if err = op(); err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return err
		}
	}
	return err
}

// publishVaultedAsync signs + vaults the event SYNCHRONOUSLY (so a bad signer surfaces to the
// caller and the change is durable in the local system-of-record at once), then hands it to
// the background drive-publish queue. Drive-node mutations use it so a move / adopt / rename
// / delete returns as soon as the change is local (vault + pending overlay), instead of
// blocking the request on a relay round-trip per node (the cost that made a bulk move of N
// files take N x ~seconds). A relay miss is logged and left to the eventvault reseed, which
// is the durability guarantee regardless. The signing step is retried synchronously because
// a flaky NIP-07 bridge can blip, and a signature is the prerequisite for both the vault
// capture and the relay push; re-signing the same content yields the same event id, so the
// vault write stays idempotent.
func (d *Dashboard) publishVaultedAsync(ctx context.Context, sess *session.Session, ev nostr.Event) error {
	if err := retryLinear(ctx, 3, 200*time.Millisecond, func() error {
		return d.signAndVault(ctx, sess, &ev)
	}); err != nil {
		return err
	}
	d.invalidateCacheFor(sess.Pubkey)
	d.enqueueDrivePush(sess, ev)
	return nil
}

// pushToRelaysRetry re-pushes an already-signed event with a few backoff retries, so a
// transient relay failure doesn't abandon the change to the reseed sooner than necessary.
// Safe to repeat: the replaceable 30630 nodes and NIP-09 deletes are idempotent, and the
// event is already signed so no signer round-trip is needed. Aborts if the context is done.
func (d *Dashboard) pushToRelaysRetry(ctx context.Context, sess *session.Session, ev nostr.Event) error {
	return retryLinear(ctx, 3, time.Second, func() error { return d.pushToRelays(sess, ev) })
}

// The drive-publish queue: a BOUNDED background pipeline between drive mutations and the
// relays, replacing goroutine-per-mutation (which let a large import against a hanging relay
// accumulate thousands of goroutines, each holding a signed event, draining at the relay's
// pace). Entries are COALESCED per (author, kind, node id): 30630 nodes are addressable-
// replaceable, so if a node is edited again while its previous version still waits in the
// queue, the newer version simply replaces it in place, only the latest version of any node
// is ever pushed. Order slots are only spent on keys not already queued, so the channel
// bounds distinct pending NODES, not mutations. If the queue is genuinely full (drivePubDepth
// distinct nodes awaiting a hanging relay), the overflow is dropped from the queue and left
// to the vault reseed, which is the durability guarantee regardless; that drop is logged.

// drivePush is one queued relay push: the latest signed version of one node.
type drivePush struct {
	sess *session.Session
	ev   nostr.Event
}

// drivePubDepth bounds how many DISTINCT nodes may await a relay push. Far beyond any
// interactive burst; a bulk import larger than this against a dead relay overflows to the
// reseed instead of growing memory.
const drivePubDepth = 4096

func drivePushKey(ev *nostr.Event) string {
	return ev.PubKey + "|" + strconv.Itoa(ev.Kind) + ":" + ev.Tags.GetD()
}

// enqueueDrivePush queues (or coalesces) an already-signed event for background relay
// delivery. Never blocks the caller.
func (d *Dashboard) enqueueDrivePush(sess *session.Session, ev nostr.Event) {
	key := drivePushKey(&ev)
	d.drivePubMu.Lock()
	_, queued := d.drivePubQueue[key]
	d.drivePubQueue[key] = drivePush{sess: sess, ev: ev}
	d.drivePubMu.Unlock()
	if queued {
		return // coalesced onto the already-queued slot; the worker will take the latest
	}
	select {
	case d.drivePubOrder <- key:
	default:
		// Queue full: drop this node's push and lean on the vault reseed (the event is
		// already durably vaulted). Logged so a hanging-relay backlog is visible.
		d.drivePubMu.Lock()
		delete(d.drivePubQueue, key)
		d.drivePubMu.Unlock()
		log.Printf("drive publish queue full (%d nodes pending); leaving %s to the vault reseed", drivePubDepth, ev.Tags.GetD())
	}
}

// drivePubWorker is one of drivePublishConcurrency background workers draining the queue.
// Runs for the process lifetime.
func (d *Dashboard) drivePubWorker() {
	for key := range d.drivePubOrder {
		d.drivePubMu.Lock()
		p, ok := d.drivePubQueue[key]
		delete(d.drivePubQueue, key)
		d.drivePubMu.Unlock()
		if !ok {
			continue // overflow path already dropped it
		}
		ctx, cancel := context.WithTimeout(context.Background(), publishTimeout*3)
		if err := d.pushToRelaysRetry(ctx, p.sess, p.ev); err != nil {
			log.Printf("drive publish (kind %d): no relay accepted; left to the vault reseed: %v", p.ev.Kind, err)
		}
		cancel()
	}
}
