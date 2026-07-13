// Package browsersign bridges the daemon's Signer interface to a NIP-07 browser
// extension over plain HTTP long-poll. The browser holds the key (window.nostr),
// so the daemon can't sign directly the way it can with a bunker; instead a
// Signer here enqueues each sign/NIP-44 request, the operator's browser polls for
// it, performs it via window.nostr, and posts the result back. To every existing
// handler the result is an ordinary signer.Signer — so NIP-07 reaches full parity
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
	req  Request
	done chan Result
}

// Hub routes requests to a single polling browser and their results back. hanami
// is single-user, so one hub serves the active session.
type Hub struct {
	incoming chan *job
	mu       sync.Mutex
	jobs     map[string]*job
	seq      atomic.Uint64
	pollers  atomic.Int32 // browsers currently long-polling for work
}

// ErrNoBrowser is returned when no browser is available to sign — notably during
// the very page render that would bootstrap the signing loop (chicken-and-egg).
// Callers that can degrade (e.g. render the library and unlock private files
// afterward) should treat it as "not yet", not a hard failure.
var ErrNoBrowser = errors.New("browser signer not connected")

func NewHub() *Hub {
	return &Hub{incoming: make(chan *job, 64), jobs: map[string]*job{}}
}

// Polling reports whether a browser is currently polling for work.
func (h *Hub) Polling() bool { return h.pollers.Load() > 0 }

// do enqueues a request and blocks for its result (bounded by signTimeout or ctx).
func (h *Hub) do(ctx context.Context, req Request) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, signTimeout)
	defer cancel()

	// If nobody is polling, don't hang: wait a short grace (covering the gap
	// between a browser's poll cycles) then fail fast. This is what stops a page
	// render that needs a signature from deadlocking against the browser that is
	// still loading that same page.
	if !h.awaitPoller(ctx) {
		return Result{}, ErrNoBrowser
	}

	req.ID = strconv.FormatUint(h.seq.Add(1), 10)
	j := &job{req: req, done: make(chan Result, 1)}
	h.mu.Lock()
	h.jobs[req.ID] = j
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.jobs, req.ID)
		h.mu.Unlock()
	}()

	select {
	case h.incoming <- j:
	case <-ctx.Done():
		return Result{}, errors.New("browser signer unavailable — open hanami in a tab with your Nostr extension")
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

// awaitPoller returns true as soon as a browser is polling, or false after a
// short grace with none (fast-fail for render-time signing before the loop is up).
func (h *Hub) awaitPoller(ctx context.Context) bool {
	if h.pollers.Load() > 0 {
		return true
	}
	deadline := time.NewTimer(300 * time.Millisecond)
	defer deadline.Stop()
	tick := time.NewTicker(15 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if h.pollers.Load() > 0 {
				return true
			}
		case <-deadline.C:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

// Next returns the next queued request for the poll handler, blocking until one
// arrives or ctx is done (a long-poll timeout, in which case ok is false).
func (h *Hub) Next(ctx context.Context) (Request, bool) {
	h.pollers.Add(1)
	defer h.pollers.Add(-1)
	select {
	case j := <-h.incoming:
		return j.req, true
	case <-ctx.Done():
		return Request{}, false
	}
}

// Deliver routes a browser result to the waiting request.
func (h *Hub) Deliver(r Result) {
	h.mu.Lock()
	j := h.jobs[r.ID]
	h.mu.Unlock()
	if j != nil {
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
	r, err := s.hub.do(ctx, Request{Kind: "sign", Event: ev})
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
	r, err := s.hub.do(ctx, Request{Kind: "nip44_encrypt", Peer: peer, Text: plaintext})
	if err != nil {
		return "", err
	}
	return r.Text, nil
}

func (s *Signer) NIP44Decrypt(ctx context.Context, peer, ciphertext string) (string, error) {
	r, err := s.hub.do(ctx, Request{Kind: "nip44_decrypt", Peer: peer, Text: ciphertext})
	if err != nil {
		return "", err
	}
	return r.Text, nil
}
