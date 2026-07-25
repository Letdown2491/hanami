// Package browsersign bridges the daemon's Signer interface to a NIP-07 browser
// extension over plain HTTP long-poll. The browser holds the key (window.nostr),
// so the daemon can't sign directly the way it can with a bunker; instead a
// Signer here enqueues each sign/NIP-44 request, the operator's browser polls for
// it, performs it via window.nostr, and posts the result back. To every existing
// handler the result is an ordinary signer.Signer, so NIP-07 reaches full parity
// with a bunker without changing any publish/upload/private-file code path.
package browsersign

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nbd-wtf/go-nostr"
)

// signTimeout bounds how long a handler waits for the browser to sign before
// giving up (e.g. the tab was closed).
const signTimeout = 45 * time.Second

// pollFreshness is how recently the browser must have polled for a MOMENTARY gap
// with no active poller (between poll cycles, or while it's busy performing another
// job) to still count as connected: the sign job is then queued for the returning
// poller instead of fast-failing. It must exceed the caller's long-poll wait
// (signPollWait, 25s in the dashboard) so a live-but-idle browser never looks gone.
const pollFreshness = 30 * time.Second

// Request is a job handed to the browser.
type Request struct {
	ID    string       `json:"id"`
	Kind  string       `json:"kind"` // "sign" | "nip44_encrypt" | "nip44_decrypt"
	Event *nostr.Event `json:"event,omitempty"`
	Peer  string       `json:"peer,omitempty"`
	Text  string       `json:"text,omitempty"`
}

// Result is the browser's answer.
type Result struct {
	ID    string       `json:"id"`
	Event *nostr.Event `json:"event,omitempty"`
	Text  string       `json:"text,omitempty"`
	Error string       `json:"error,omitempty"`
}

type job struct {
	req     Request
	pubkey  string // the session this job belongs to; only its browser may serve it
	done    chan Result
	expires time.Time // do()'s deadline: past it the waiter is gone, so the job must not be handed to a browser
}

// pkQueue is one member's pending jobs plus how many of their browsers are polling.
type pkQueue struct {
	incoming chan *job
	pollers  atomic.Int32
	lastPoll atomic.Int64 // unix nanos of the most recent poll activity; tells "browser in its poll loop, momentarily busy/between cycles" from "no browser"
}

// live is THE liveness rule, shared by job admission (available) and UI readiness
// (Connected) so they can never disagree: a poller is present now, or one was active
// within pollFreshness (between poll cycles, or busy performing a job).
func (q *pkQueue) live() bool {
	if q.pollers.Load() > 0 {
		return true
	}
	last := q.lastPoll.Load()
	return last > 0 && time.Since(time.Unix(0, last)) < pollFreshness
}

// Hub routes NIP-07 signing/decrypt jobs to the polling browser that owns the
// job's pubkey, and results back. Jobs are queued PER PUBKEY: with several NIP-07
// members signed in at once, one member's job is never handed to another member's
// browser (which would break signing and hand one member's ciphertext to another
// member's extension).
type Hub struct {
	mu   sync.Mutex
	byPK map[string]*pkQueue // pubkey -> queue
	jobs map[string]*job     // id -> job, for Deliver (ids are globally unique)
	seq  atomic.Uint64
}

// ErrNoBrowser is returned when no browser is available to sign, notably during
// the very page render that would bootstrap the signing loop (chicken-and-egg).
// Callers that can degrade (e.g. render the library and unlock private files
// afterward) should treat it as "not yet", not a hard failure.
var ErrNoBrowser = errors.New("browser signer not connected")

func NewHub() *Hub {
	return &Hub{byPK: map[string]*pkQueue{}, jobs: map[string]*job{}}
}

// queue returns pubkey's job queue, creating it on first use.
func (h *Hub) queue(pubkey string) *pkQueue {
	h.mu.Lock()
	defer h.mu.Unlock()
	q := h.byPK[pubkey]
	if q == nil {
		q = &pkQueue{incoming: make(chan *job, 64)}
		h.byPK[pubkey] = q
	}
	return q
}

// Polling reports whether pubkey's browser is currently polling for work.
func (h *Hub) Polling(pubkey string) bool { return h.queue(pubkey).pollers.Load() > 0 }

// Connected reports whether pubkey's browser is live: polling right now, or active within
// pollFreshness (between poll cycles, or busy performing a job). This is the rule do() uses
// to decide a job may queue, exposed so UI readiness checks (the reconnect banner, drive
// gating) agree with it: the raw Polling() count is legitimately 0 in those windows, so
// keying UI state on it made random renders treat a healthy signer as disconnected.
func (h *Hub) Connected(pubkey string) bool { return h.queue(pubkey).live() }

// do enqueues a request for pubkey's browser and blocks for its result (bounded
// by signTimeout or ctx).
func (h *Hub) do(ctx context.Context, pubkey string, req Request) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, signTimeout)
	defer cancel()
	q := h.queue(pubkey)

	// Only fast-fail when the browser really isn't there. A poller present now, or one
	// that polled within pollFreshness (it's in its loop but momentarily between cycles
	// or busy signing another job), counts as connected: the job is queued below and waits
	// for the returning poller, so concurrent/rapid signs (e.g. a burst of external /list
	// auths) no longer race the single poll loop and fail. Only a browser that hasn't
	// polled recently (tab closed, or the first-render race before the loop starts) falls
	// to the short grace and then ErrNoBrowser, so a render that needs a signature still
	// degrades gracefully instead of deadlocking.
	if !h.available(ctx, q) {
		return Result{}, ErrNoBrowser
	}

	req.ID = strconv.FormatUint(h.seq.Add(1), 10)
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(signTimeout)
	}
	j := &job{req: req, pubkey: pubkey, done: make(chan Result, 1), expires: deadline}
	h.mu.Lock()
	h.jobs[req.ID] = j
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.jobs, req.ID)
		h.mu.Unlock()
	}()

	select {
	case q.incoming <- j:
	case <-ctx.Done():
		return Result{}, errors.New("browser signer unavailable, open hanami in a tab with your Nostr extension")
	}
	select {
	case r := <-j.done:
		if r.Error != "" {
			return Result{}, errors.New(r.Error)
		}
		return r, nil
	case <-ctx.Done():
		return Result{}, errors.New("browser signer timed out")
	}
}

// available reports whether pubkey's browser can take a job: a poller is present now,
// or one polled within pollFreshness (in its loop, momentarily busy/between cycles) so
// the job should queue and wait for it. Otherwise it falls to awaitPoller's short grace
// (the first-render race) and, failing that, reports not-connected.
func (h *Hub) available(ctx context.Context, q *pkQueue) bool {
	if q.live() {
		return true
	}
	return h.awaitPoller(ctx, q)
}

// touch records browser activity for pubkey (a poll or a delivered result), feeding the
// freshness window Connected/available key on.
func (h *Hub) touch(pubkey string) { h.queue(pubkey).lastPoll.Store(time.Now().UnixNano()) }

// awaitPoller returns true as soon as a browser is polling q, or false after a
// short grace with none (fast-fail for render-time signing before the loop is up).
func (h *Hub) awaitPoller(ctx context.Context, q *pkQueue) bool {
	if q.pollers.Load() > 0 {
		return true
	}
	deadline := time.NewTimer(300 * time.Millisecond)
	defer deadline.Stop()
	tick := time.NewTicker(15 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if q.pollers.Load() > 0 {
				return true
			}
		case <-deadline.C:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

// Next returns the next queued request for pubkey's poll handler, blocking until
// one arrives or ctx is done (a long-poll timeout, in which case ok is false).
func (h *Hub) Next(ctx context.Context, pubkey string) (Request, bool) {
	q := h.queue(pubkey)
	q.pollers.Add(1)
	q.lastPoll.Store(time.Now().UnixNano())
	defer func() {
		// Record the poll boundary BEFORE dropping the count, so a do() that observes
		// pollers==0 immediately after sees a fresh lastPoll (and queues, not fast-fails).
		q.lastPoll.Store(time.Now().UnixNano())
		q.pollers.Add(-1)
	}()
	for {
		select {
		case j := <-q.incoming:
			// Skip a job whose waiter already timed out (its do() returned): handing it
			// over would make the next browser burn extension work, possibly an approval
			// prompt, on a sign whose result Deliver would just discard. This is how
			// jobs queued while no browser was around (e.g. right after a tab closed
			// inside the freshness window) drain instead of replaying later.
			if time.Now().After(j.expires) {
				continue
			}
			return j.req, true
		case <-ctx.Done():
			return Request{}, false
		}
	}
}

// Deliver routes a browser result to the waiting request, but only if it comes
// from the session that owns that job. Job ids are sequential/guessable, so this
// stops one member from injecting a result for another member's pending job.
func (h *Hub) Deliver(pubkey string, r Result) {
	h.touch(pubkey) // a browser posting a result is alive, even if this job already timed out
	h.mu.Lock()
	j := h.jobs[r.ID]
	h.mu.Unlock()
	if j != nil && j.pubkey == pubkey {
		select {
		case j.done <- r:
		default:
		}
	}
}

// NewSigner builds a signer.Signer-compatible signer bound to this hub for pubkey.
func (h *Hub) NewSigner(pubkey string) *Signer { return &Signer{hub: h, pubkey: pubkey} }

// Signer implements the daemon's Signer interface by round-tripping to the browser.
type Signer struct {
	hub    *Hub
	pubkey string
}

func (s *Signer) PublicKey() string { return s.pubkey }

func (s *Signer) SignEvent(ctx context.Context, ev *nostr.Event) error {
	r, err := s.hub.do(ctx, s.pubkey, Request{Kind: "sign", Event: ev})
	if err != nil {
		return err
	}
	if r.Event == nil {
		return errors.New("browser returned no signed event")
	}
	// The browser must sign as the session's own key with a valid signature.
	if r.Event.PubKey != s.pubkey {
		return errors.New("event signed by an unexpected key")
	}
	if ok, err := r.Event.CheckSignature(); !ok || err != nil {
		return errors.New("browser returned an invalid signature")
	}
	*ev = *r.Event
	return nil
}

func (s *Signer) NIP44Encrypt(ctx context.Context, peer, plaintext string) (string, error) {
	r, err := s.hub.do(ctx, s.pubkey, Request{Kind: "nip44_encrypt", Peer: peer, Text: plaintext})
	if err != nil {
		return "", err
	}
	return r.Text, nil
}

func (s *Signer) NIP44Decrypt(ctx context.Context, peer, ciphertext string) (string, error) {
	r, err := s.hub.do(ctx, s.pubkey, Request{Kind: "nip44_decrypt", Peer: peer, Text: ciphertext})
	if err != nil {
		return "", err
	}
	return r.Text, nil
}
