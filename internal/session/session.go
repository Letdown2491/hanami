// Package session holds hanami's sign-in state: a set of in-memory sessions the
// daemon serves, one per signed-in browser, keyed by an opaque cookie token. A
// session signs with a NIP-46 bunker or a NIP-07 browser bridge. On connect it
// discovers the user's Blossom servers so the library can be assembled across them.
//
// Multiple sessions can be live at once (multi-member): every accessor is keyed
// by the request's cookie, so concurrent users never see each other's state.
//
// Discovery is injected as a Discoverer so the networked relay lookup can be
// stubbed in tests; production wires it to the real NIP-65 / kind-10063 lookup.
package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/signer"
)

// CookieName is the session cookie that binds a browser to its session. Reaching
// the port is not, by itself, authentication; the cookie's token is.
const CookieName = "hanami_session"

// newToken mints a random opaque session token (256-bit, unguessable, so a map
// lookup by the token is a safe authentication check).
func newToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Discoverer resolves a pubkey's Blossom servers and relays (networked).
type Discoverer func(ctx context.Context, pubkey string) (servers, relays []string)

// Session is one active sign-in.
type Session struct {
	Pubkey  string
	Signer  signer.Signer // signs uploads/events; nil only if the session has no signer
	Servers []string
	Relays  []string
	PassKey []byte // derived AES key for a passphrase-locked private list (in-memory only)
	Token   string // opaque cookie token binding a browser to this session

	cancel context.CancelFunc // releases a bunker's response subscription on disconnect; nil otherwise
	pool   *nostr.SimplePool  // the relay pool THIS session owns (a fresh bunker sign-in); nil when it rides the shared process pool
}

// CanUpload reports whether the session can sign (has a signer).
func (s *Session) CanUpload() bool { return s != nil && s.Signer != nil }

// entry is one live session plus the bookkeeping the Manager keeps for it.
type entry struct {
	sess      *Session
	persisted *Persisted    // nil when the session isn't persistable (Adopt / local key)
	discovery chan struct{} // closed when this session's latest background discovery finishes
	created   time.Time     // for per-pubkey eviction (oldest-first)
}

// maxSessionsPerPubkey caps concurrent sessions for a single pubkey, so a member
// (a whitelisted key) scripting repeated valid sign-ins can't grow the session map,
// its background goroutines, or session.json without bound. Generous for real
// multi-device use; a 9th... (17th) sign-in evicts that pubkey's oldest session.
const maxSessionsPerPubkey = 16

// discoverAttempts / discoverRetryDelay bound how hard background discovery retries when the
// Blossom server list comes back empty (a transient relay miss), so a flaky sign-in still
// resolves the user's servers instead of leaving the session empty. Small and background.
const (
	discoverAttempts   = 3
	discoverRetryDelay = 2 * time.Second
)

// Manager owns the set of live sessions, keyed by cookie token.
type Manager struct {
	mu            sync.RWMutex
	sessions      map[string]*entry
	pending       map[string]Persisted // bunker sessions whose restore failed transiently, kept (and re-persisted) while a background retry runs, so a bunker outage at startup can't permanently log the user out
	discover      Discoverer
	persist       *FileStore                    // optional
	browserSigner func(pubkey string) SignerAny // builds a NIP-07 browser-bridge signer (optional)
	memberOK      func(pubkey string) bool      // membership predicate consulted before a persisted session is (re)installed; nil = allow (tests)
	clientMeta    signer.ClientMetadata         // NIP-46 client metadata sent with `connect` so a bunker can name this client
	onEnded       func(pubkey string)           // fired when a session ends permanently; see WithSessionEnded
}

// SignerAny is an alias for signer.Signer, kept so callers that only need "some
// signer" don't have to name the package. Any *signer.LocalSigner,
// *signer.BunkerSigner, or *browsersign.Signer fits.
type SignerAny = signer.Signer

// WithBrowserSigner installs a factory that mints a browser-bridge signer for a
// NIP-07 sign-in (the browser holds the key). Without it, NIP-07 sessions are
// signer-less (browse-only).
func (m *Manager) WithBrowserSigner(f func(pubkey string) SignerAny) *Manager {
	m.browserSigner = f
	return m
}

func (m *Manager) newBrowserSigner(pubkey string) signer.Signer {
	if m.browserSigner == nil {
		return nil
	}
	return m.browserSigner(pubkey)
}

// NewManager builds a Manager with the given (networked) discoverer.
func NewManager(discover Discoverer) *Manager {
	return &Manager{sessions: map[string]*entry{}, pending: map[string]Persisted{}, discover: discover}
}

// WithClientMetadata sets what a NIP-46 signer shows the user when it labels this
// connection (NIP-46 optional_client_metadata, sent with `connect`). Without it a
// bunker can only display hanami's raw client pubkey, since a bunker:// token
// carries nothing identifying the client.
func (m *Manager) WithClientMetadata(meta signer.ClientMetadata) *Manager {
	m.clientMeta = meta
	return m
}

// WithSessionEnded installs a callback fired when a session ends PERMANENTLY (the
// same set endSession sends NIP-46 logout for), so the rest of the daemon can stop
// work it was doing on that member's behalf. It is handed the pubkey, not the
// session, because the useful question is almost always "does this member still
// have any way to sign?", which the callback answers by asking the manager.
//
// Fired on its own goroutine: eviction at the session cap runs under the manager's
// lock, and a callback that reads sessions back would deadlock.
func (m *Manager) WithSessionEnded(f func(pubkey string)) *Manager {
	m.onEnded = f
	return m
}

// WithPersistence enables saving/restoring sessions to disk.
func (m *Manager) WithPersistence(fs *FileStore) *Manager {
	m.persist = fs
	return m
}

// WithMemberCheck installs the membership predicate consulted before a PERSISTED session is
// (re)installed: a restart, or a pending bunker restore's background retry, must not
// resurrect access for a pubkey removed from the whitelist while its session sat on disk.
// (Live-session sign-ins are membership-checked by their handlers; this closes the
// restore-time gap. The predicate reads current config state, so runtime removals count.)
func (m *Manager) WithMemberCheck(f func(pubkey string) bool) *Manager {
	m.memberOK = f
	return m
}

func (m *Manager) allowed(pubkey string) bool {
	return m.memberOK == nil || m.memberOK(pubkey)
}

// EvictPubkey ends every live session AND pending bunker restore for pubkey (used when a
// member is removed, so a restore retry can't reinstall access afterwards), then persists.
func (m *Manager) EvictPubkey(pubkey string) {
	m.mu.Lock()
	var ended []*Session
	for tok, e := range m.sessions {
		if e.sess != nil && e.sess.Pubkey == pubkey {
			ended = append(ended, e.sess)
			delete(m.sessions, tok)
		}
	}
	for tok, p := range m.pending {
		if p.Pubkey == pubkey {
			delete(m.pending, tok)
		}
	}
	m.mu.Unlock()
	for _, s := range ended {
		m.endSession(s) // removing a member ends their sessions for good; see endSession
	}
	m.saveAll()
}

// snapshot copies a session so callers read Servers/Relays/PassKey safely while
// background discovery mutates the live one.
func snapshot(s *Session) *Session {
	if s == nil {
		return nil
	}
	cp := *s
	// Teardown handles are the live session's alone: a snapshot that carried them
	// could cancel a subscription or close a pool it doesn't own.
	cp.cancel, cp.pool = nil, nil
	cp.Servers = append([]string(nil), s.Servers...)
	cp.Relays = append([]string(nil), s.Relays...)
	cp.PassKey = append([]byte(nil), s.PassKey...)
	return &cp
}

// ForRequest resolves the session bound to r's cookie, or nil. This is the
// per-request authentication gate: a missing or unknown cookie yields nil even
// though other sessions exist server-side.
func (m *Manager) ForRequest(r *http.Request) *Session {
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if e := m.sessions[c.Value]; e != nil {
		return snapshot(e.sess)
	}
	return nil
}

// Session returns a snapshot of the session with the given token, or nil. Used
// right after a connect (before the cookie is set) to inspect the new session.
func (m *Manager) Session(token string) *Session {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if e := m.sessions[token]; e != nil {
		return snapshot(e.sess)
	}
	return nil
}

// Sessions returns a snapshot of every live session, for background jobs that
// act on all signed-in users (e.g. the durability scrub).
func (m *Manager) Sessions() []*Session {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*Session, 0, len(m.sessions))
	for _, e := range m.sessions {
		out = append(out, snapshot(e.sess))
	}
	return out
}

// SetPassKey caches the derived passphrase key on one session (in memory only;
// cleared on disconnect). No-op if the token is unknown.
func (m *Manager) SetPassKey(token string, key []byte) {
	m.mu.Lock()
	if e := m.sessions[token]; e != nil {
		e.sess.PassKey = key
	}
	m.mu.Unlock()
}

// SetServers replaces one session's Blossom server list (after the user edits +
// republishes their kind:10063).
func (m *Manager) SetServers(token string, servers []string) {
	m.mu.Lock()
	if e := m.sessions[token]; e != nil {
		e.sess.Servers = append([]string(nil), servers...)
		if e.persisted != nil {
			e.persisted.Servers = append([]string(nil), servers...) // persist a manual edit too
		}
	}
	m.mu.Unlock()
	m.saveAll()
}

// SetRelays replaces one session's relay list (after a kind:10002 edit).
func (m *Manager) SetRelays(token string, relays []string) {
	m.mu.Lock()
	if e := m.sessions[token]; e != nil {
		e.sess.Relays = append([]string(nil), relays...)
		if e.persisted != nil {
			e.persisted.Relays = append([]string(nil), relays...)
		}
	}
	m.mu.Unlock()
	m.saveAll()
}

// install adds a session to the set. p is its persistable form, or nil.
func (m *Manager) install(s *Session, p *Persisted) {
	m.mu.Lock()
	// Seed a fresh session's server/relay list from another live session for the SAME pubkey
	// when it would otherwise be empty. A sign-in whose discovery is slow or fails (unreachable
	// relays, a transient QuerySingle miss) then still opens with the user's known locations
	// instead of empty, which would show "1 copy / add a server" and skip cross-server
	// durability. Discovery still runs (and can update them); this only fills an empty start.
	if len(s.Servers) == 0 || len(s.Relays) == 0 {
		srv, rel := m.knownForLocked(s.Pubkey)
		if len(s.Servers) == 0 && len(srv) > 0 {
			s.Servers = srv
			if p != nil {
				p.Servers = append([]string(nil), srv...)
			}
		}
		if len(s.Relays) == 0 && len(rel) > 0 {
			s.Relays = rel
			if p != nil {
				p.Relays = append([]string(nil), rel...)
			}
		}
	}
	m.evictOldestForLocked(s.Pubkey, maxSessionsPerPubkey-1) // make room for the new one
	if old := m.sessions[s.Token]; old != nil && old.sess != s {
		m.endSession(old.sess) // token reuse must not strand the old session's pool
	}
	m.sessions[s.Token] = &entry{sess: s, persisted: p, created: time.Now()}
	m.mu.Unlock()
}

// knownForLocked returns the most recently-created live session's non-empty servers/relays
// for pubkey, so a new session of the same key can inherit them. Caller holds m.mu.
func (m *Manager) knownForLocked(pubkey string) (servers, relays []string) {
	var best *entry
	for _, e := range m.sessions {
		if e.sess == nil || e.sess.Pubkey != pubkey {
			continue
		}
		if len(e.sess.Servers) == 0 && len(e.sess.Relays) == 0 {
			continue
		}
		if best == nil || e.created.After(best.created) {
			best = e
		}
	}
	if best != nil {
		servers = append([]string(nil), best.sess.Servers...)
		relays = append([]string(nil), best.sess.Relays...)
	}
	return servers, relays
}

// evictOldestForLocked trims the sessions for pubkey down to at most keep, dropping
// the oldest first (and cancelling any bunker response subscription so its goroutine
// doesn't leak). Caller holds m.mu.
func (m *Manager) evictOldestForLocked(pubkey string, keep int) {
	var mine []*entry
	for _, e := range m.sessions {
		if e.sess != nil && e.sess.Pubkey == pubkey {
			mine = append(mine, e)
		}
	}
	if len(mine) <= keep {
		return
	}
	sort.Slice(mine, func(i, j int) bool { return mine[i].created.Before(mine[j].created) })
	for _, e := range mine[:len(mine)-keep] {
		m.endSession(e.sess) // permanent: releases the bunker approval and its sockets
		delete(m.sessions, e.sess.Token)
	}
}

// saveAll writes every persistable session to disk (the whole set, so an add or
// remove is reflected atomically).
func (m *Manager) saveAll() {
	if m.persist == nil {
		return
	}
	m.mu.RLock()
	ps := make([]Persisted, 0, len(m.sessions)+len(m.pending))
	for _, e := range m.sessions {
		if e.persisted != nil {
			ps = append(ps, *e.persisted)
		}
	}
	// Pending bunker restores are still real sign-ins: keep them on disk so a transient
	// bunker outage at startup can't prune (permanently sign out) the session.
	for _, p := range m.pending {
		ps = append(ps, p)
	}
	m.mu.RUnlock()
	_ = m.persist.SaveAll(ps)
}

// discoverAsync resolves the token's pubkey servers in the background and folds
// them into that session, so sign-in and startup never block on relays.
func (m *Manager) discoverAsync(token, pubkey string) {
	done := make(chan struct{})
	m.mu.Lock()
	if e := m.sessions[token]; e != nil {
		e.discovery = done
	}
	m.mu.Unlock()
	go func() {
		defer close(done)
		// Detached context: the request that triggered sign-in may be long gone; the
		// discoverer bounds its own time. Retry while the Blossom server list comes back
		// empty: it's resolved via a first-to-answer QuerySingle that a slow/unreachable
		// relay can transiently miss, and an empty result is exactly what left a session with
		// no servers ("1 copy / add a server") on a flaky sign-in. A user who genuinely has no
		// kind:10063 just retries a bounded number of times in the background, harmless.
		var servers, relays []string
		for attempt := 0; attempt < discoverAttempts; attempt++ {
			if attempt > 0 {
				time.Sleep(discoverRetryDelay)
			}
			servers, relays = m.discover(context.Background(), pubkey)
			if len(servers) > 0 {
				break
			}
		}
		changed := false
		m.mu.Lock()
		if e := m.sessions[token]; e != nil && e.sess.Pubkey == pubkey {
			// Guard: an empty result is almost always a transient relay failure (a slow or
			// unreachable relay), not an intentionally-empty list, so never let it blank a
			// good one. Only a non-empty discovery updates the session and the persisted
			// last-good copy. A real "I removed all my servers" edit goes through SetServers.
			// Only a non-empty AND actually-different result mutates + re-persists, so a
			// discovery that returns the same list (the steady state) doesn't rewrite the
			// session file on every Resync/restore.
			if len(servers) > 0 && !slices.Equal(e.sess.Servers, servers) {
				e.sess.Servers = servers
				changed = true
			}
			if len(relays) > 0 && !slices.Equal(e.sess.Relays, relays) {
				e.sess.Relays = relays
				changed = true
			}
			if changed && e.persisted != nil {
				e.persisted.Servers = append([]string(nil), e.sess.Servers...)
				e.persisted.Relays = append([]string(nil), e.sess.Relays...)
			}
		}
		m.mu.Unlock()
		if changed {
			m.saveAll() // persist the last-good so the next restart restores it before re-discovery
		}
	}()
}

// WaitDiscovery blocks until the token's in-flight background discovery finishes.
// Mainly for tests and callers that want a fully-resolved view before rendering.
func (m *Manager) WaitDiscovery(token string) {
	m.mu.RLock()
	var ch chan struct{}
	if e := m.sessions[token]; e != nil {
		ch = e.discovery
	}
	m.mu.RUnlock()
	if ch != nil {
		<-ch
	}
}

// WaitDiscoveryFor waits up to d for the token's background discovery to finish,
// then proceeds regardless. Used on sign-in so the library lands populated for
// reachable relays without hanging forever on dead ones.
func (m *Manager) WaitDiscoveryFor(token string, d time.Duration) {
	m.mu.RLock()
	var ch chan struct{}
	if e := m.sessions[token]; e != nil {
		ch = e.discovery
	}
	m.mu.RUnlock()
	if ch == nil {
		return
	}
	select {
	case <-ch:
	case <-time.After(d):
	}
}

// Resync re-runs discovery for one session (a manual refresh), blocking up to d.
func (m *Manager) Resync(token string, d time.Duration) {
	m.mu.RLock()
	pubkey := ""
	if e := m.sessions[token]; e != nil {
		pubkey = e.sess.Pubkey
	}
	m.mu.RUnlock()
	if pubkey == "" {
		return
	}
	m.discoverAsync(token, pubkey)
	m.WaitDiscoveryFor(token, d)
}

// ConnectNIP07 signs in an authenticated identity from a verified NIP-98 event.
// The key lives in the browser extension (signing is client-side via the bridge).
// Returns the new session's cookie token.
func (m *Manager) ConnectNIP07(ctx context.Context, pubkey string) string {
	tok := newToken()
	m.install(&Session{Pubkey: pubkey, Signer: m.newBrowserSigner(pubkey), Token: tok},
		&Persisted{Kind: "nip07", Pubkey: pubkey, Token: tok})
	m.saveAll()
	m.discoverAsync(tok, pubkey)
	return tok
}

// ConnectBunker signs in with a NIP-46 bunker (full signing). clientSecretHex is
// an ephemeral client key. This sign-in creates and OWNS its relay pool, closed
// when the session ends; a restored session rides the shared process pool
// instead. Returns the new session's cookie token.
func (m *Manager) ConnectBunker(ctx context.Context, clientSecretHex, bunkerURL string) (string, error) {
	// This sign-in gets its OWN relay pool, created here so it is closed here too.
	// It carries only this session's NIP-46 traffic, so it must not outlive the
	// session: a pool per sign-in that nobody closes leaves a websocket open for
	// the process lifetime, including for attempts that never became a session.
	// Closing needs both steps, because go-nostr builds each relay on
	// context.Background(), so cancelling the pool alone leaves the socket up.
	pool := nostr.NewSimplePool(context.Background())
	// The bunker's response-listener subscription must outlive this sign-in, it
	// serves every later SignEvent/decrypt. nip46 binds that subscription to the
	// connect context, so we run the connect on a background context (process
	// lifetime) and bound only the handshake by racing it against ctx. On
	// timeout/failure we cancel the background context so a stuck connect can't
	// leak. (Binding it to the request context, as before, killed the signer the
	// moment the sign-in handler returned.)
	bunkerCtx, bunkerCancel := context.WithCancel(context.Background())
	type result struct {
		bs  *signer.BunkerSigner
		err error
	}
	ch := make(chan result, 1)
	go func() {
		bs, err := signer.ConnectBunker(bunkerCtx, clientSecretHex, bunkerURL, pool, m.clientMeta)
		ch <- result{bs, err}
	}()
	var bs *signer.BunkerSigner
	select {
	case r := <-ch:
		if r.err != nil {
			bunkerCancel()
			signer.ClosePool(pool, "bunker connect failed") // never became a session
			return "", r.err
		}
		bs = r.bs
	case <-ctx.Done():
		// We gave up, but the connect is still running and may yet succeed. Let it
		// finish before tearing down, so a late success doesn't leave the bunker
		// holding an approval for a client key nobody will ever use, and so the
		// pool sweep can't miss a relay that was still dialing.
		go func() {
			r := <-ch
			bunkerCancel()
			if r.err == nil && r.bs != nil {
				r.bs.Logout(context.Background())
			}
			signer.ClosePool(pool, "bunker connect timed out")
		}()
		return "", errors.New("bunker connect timed out")
	}
	tok := newToken()
	m.install(&Session{Pubkey: bs.PublicKey(), Signer: bs, Token: tok, cancel: bunkerCancel, pool: pool}, &Persisted{
		Kind:            "bunker",
		Pubkey:          bs.PublicKey(),
		ClientSecretHex: clientSecretHex,
		BunkerURL:       bunkerURL,
		Token:           tok,
	})
	m.saveAll()
	m.discoverAsync(tok, bs.PublicKey())
	return tok, nil
}

// Restore rebuilds sessions from disk on startup: bunker sessions reconnect
// without re-approval. Returns the first reconnect error (if any); failed and
// legacy entries are dropped from disk.
func (m *Manager) Restore(ctx context.Context, pool *nostr.SimplePool) error {
	if m.persist == nil {
		return nil
	}
	all, err := m.persist.LoadAll()
	if err != nil {
		return err
	}
	var firstErr error
	var errMu sync.Mutex
	var wg sync.WaitGroup
	for _, p := range all {
		pp := p
		switch p.Kind {
		case "nip07": // authenticated identity (client-side signer)
			if !nostr.IsValidPublicKey(p.Pubkey) || !m.allowed(p.Pubkey) {
				continue // invalid, or removed from the whitelist while persisted: drop
			}
			m.install(&Session{Pubkey: p.Pubkey, Signer: m.newBrowserSigner(p.Pubkey), Token: p.Token, Servers: pp.Servers, Relays: pp.Relays}, &pp)
			m.discoverAsync(p.Token, p.Pubkey)
		case "npub":
			// Legacy read-only sessions are no longer supported: drop them so the
			// user signs in with a real signer instead of being trapped signer-less.
			continue
		case "bunker":
			// Bunker restores run CONCURRENTLY (one slow/silent bunker must not delay the
			// other sessions' restore) and a TRANSIENT failure keeps the persisted entry
			// (as pending) and retries in the background, so a bunker or relay that is
			// momentarily down at startup can't permanently sign the user out. Pruned only
			// when permanently broken (malformed URL / non-pubkey host), no longer a
			// member, or unreachable past pendingMaxAge (the entry carries a key-equivalent
			// client secret, so an abandoned bunker must not keep one on disk forever).
			if !m.allowed(pp.Pubkey) {
				continue
			}
			if pp.FailedSince > 0 && time.Since(time.Unix(pp.FailedSince, 0)) > pendingMaxAge {
				log.Printf("session: dropping bunker session for %s…: unreachable since %s", short(pp.Pubkey), time.Unix(pp.FailedSince, 0).Format("2006-01-02"))
				continue
			}
			m.mu.Lock()
			m.pending[pp.Token] = pp
			m.mu.Unlock()
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := m.restoreBunker(ctx, pp, pool); err != nil {
					if signer.IsPermanent(err) {
						m.dropPending(pp.Token) // never connectable, or the signer failed to prove the key: prune
						log.Printf("session: bunker restore for %s… dropped permanently (%v)", short(pp.Pubkey), err)
						errMu.Lock()
						if firstErr == nil {
							firstErr = err
						}
						errMu.Unlock()
						return
					}
					m.markPendingFailed(pp.Token) // start (or continue) the age-cap clock
					log.Printf("session: bunker restore for %s… failed (%v); keeping the session and retrying in the background", short(pp.Pubkey), err)
					go m.retryBunkerRestore(pp, pool)
				}
			}()
		}
	}
	wg.Wait()   // first attempts only; background retries continue past this
	m.saveAll() // prunes dropped entries but KEEPS pending bunker restores
	return firstErr
}

// restoreBunker attempts one bunker session restore; on success it installs the session,
// clears its pending entry, and re-persists.
func (m *Manager) restoreBunker(ctx context.Context, pp Persisted, pool *nostr.SimplePool) error {
	// Subscription on a process-lifetime context (cancelled on Disconnect); the
	// GetPublicKey handshake is bounded inside RestoreBunker.
	bunkerCtx, cancel := context.WithCancel(context.Background())
	bs, err := signer.RestoreBunker(bunkerCtx, ctx, pp.ClientSecretHex, pp.BunkerURL, pp.Pubkey, pool)
	if err != nil {
		cancel()
		return err
	}
	// Re-verify membership with the CURRENT whitelist right before install: the owner may
	// have removed this member while the restore (or its background retry) was connecting,
	// and a successful handshake must not mint access for a removed member.
	if !m.allowed(bs.PublicKey()) {
		// The handshake SUCCEEDED, so this is a live signer with an approval the
		// bunker is still holding. Tear it down like any other permanent end.
		m.endSession(&Session{Pubkey: bs.PublicKey(), Signer: bs, cancel: cancel})
		m.dropPending(pp.Token)
		return nil
	}
	m.mu.Lock()
	if _, still := m.pending[pp.Token]; !still {
		// Disconnected (or already restored) while we were connecting: don't
		// resurrect. The handshake succeeded, so release the approval too.
		m.mu.Unlock()
		m.endSession(&Session{Pubkey: bs.PublicKey(), Signer: bs, cancel: cancel})
		return nil
	}
	delete(m.pending, pp.Token)
	m.mu.Unlock()
	pp.FailedSince = 0 // reconnected: reset the age-cap clock
	// No pool: a restored session rides the SHARED process pool (cmd/hanami/main.go),
	// which also carries discovery and every dashboard relay read. Closing that on one
	// session's teardown would break relay connectivity for the whole daemon.
	m.install(&Session{Pubkey: bs.PublicKey(), Signer: bs, Token: pp.Token, cancel: cancel, Servers: pp.Servers, Relays: pp.Relays}, &pp)
	m.discoverAsync(pp.Token, bs.PublicKey())
	m.saveAll()
	return nil
}

// pendingMaxAge bounds how long a transiently-failing bunker session is kept and retried
// across restarts before being dropped: long enough to ride out a real outage, short enough
// that an abandoned bunker doesn't leave its key-equivalent client secret on disk forever.
const pendingMaxAge = 7 * 24 * time.Hour

// markPendingFailed stamps the age-cap clock on a pending entry's FIRST failure (later
// failures keep the original timestamp, so the cap measures total unreachable time).
func (m *Manager) markPendingFailed(token string) {
	m.mu.Lock()
	if p, ok := m.pending[token]; ok && p.FailedSince == 0 {
		p.FailedSince = time.Now().Unix()
		m.pending[token] = p
	}
	m.mu.Unlock()
}

// bunkerRestoreRetryDelays is the background retry schedule after a transient restore
// failure. Even if every retry fails, the entry stays persisted (pending), so the NEXT
// process start tries again; the user is never silently signed out by an outage.
var bunkerRestoreRetryDelays = []time.Duration{15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute}

func (m *Manager) retryBunkerRestore(pp Persisted, pool *nostr.SimplePool) {
	for _, delay := range bunkerRestoreRetryDelays {
		time.Sleep(delay)
		m.mu.RLock()
		_, still := m.pending[pp.Token]
		m.mu.RUnlock()
		if !still {
			return // disconnected meanwhile, or a concurrent path restored it
		}
		if err := m.restoreBunker(context.Background(), pp, pool); err == nil {
			log.Printf("session: bunker restore for %s… succeeded on retry", short(pp.Pubkey))
			return
		} else if signer.IsPermanent(err) {
			m.dropPending(pp.Token)
			return
		}
	}
	log.Printf("session: bunker restore for %s… still failing; will try again on the next restart", short(pp.Pubkey))
}

func (m *Manager) dropPending(token string) {
	m.mu.Lock()
	delete(m.pending, token)
	m.mu.Unlock()
	m.saveAll()
}

// short truncates a pubkey for logs.
func short(pk string) string {
	if len(pk) > 12 {
		return pk[:12]
	}
	return pk
}

// Adopt installs a pre-built session directly (a local-key sign-in whose daemon
// holds its own key, and tests). A token is minted if unset. Returns the token.
// Adopted sessions are not persisted.
func (m *Manager) Adopt(s *Session) string {
	if s.Token == "" {
		s.Token = newToken()
	}
	m.install(s, nil)
	return s.Token
}

// Disconnect removes one session (by cookie token) and updates persisted state:
// a sign-out, or a key rejected at sign-in for not being a member.
func (m *Manager) Disconnect(token string) {
	m.mu.Lock()
	e := m.sessions[token]
	delete(m.sessions, token)
	delete(m.pending, token) // a sign-out also cancels any pending bunker-restore retry
	m.mu.Unlock()
	if e != nil {
		m.endSession(e.sess)
	}
	m.saveAll()
}

// endSession tears down one session in the only order that works: cancel the
// response subscription, then tell the bunker we're done, and only then close the
// relay sockets the logout had to travel over. Closing the pool first would strand
// the logout with nothing to publish on.
//
// It also tells the bunker the session is over (NIP-46 "Ending a session"), so the
// signer can release the approval tied to a client key hanami has just destroyed
// and will never reuse.
//
// Which teardowns send it is a real distinction, not an oversight:
//   - Disconnect (sign-out, non-member at sign-in), EvictPubkey (the owner removed
//     the member), evictOldestForLocked (the per-pubkey session cap), and a
//     restore abandoned after its handshake already succeeded all end a client key
//     PERMANENTLY, so all of them send it.
//   - Process shutdown MUST NOT: the session is persisted and RestoreBunker
//     reuses the same client key without re-approval, so a logout there would
//     break staying signed in across a restart.
//   - A restore that FAILED has no live signer to send on, so there is nothing to
//     do there.
//
// Call it at most once per session: every caller removes the session from the map
// under m.mu first, so no session is torn down twice.
//
// Fire-and-forget: it runs off the caller's path, and only after the response
// subscription is cancelled, which is what keeps a late ack away from the
// listener race documented on signer.BunkerSigner. Local state is already gone
// either way; the spec says a signer must not rely on this arriving.
func (m *Manager) endSession(s *Session) {
	if s == nil {
		return
	}
	if s.cancel != nil {
		s.cancel() // end the bunker's response subscription
	}
	if m.onEnded != nil && s.Pubkey != "" {
		go m.onEnded(s.Pubkey)
	}
	lo, hasLogout := s.Signer.(signer.LogoutSigner)
	if !hasLogout && s.pool == nil {
		return
	}
	go func() {
		if hasLogout {
			lo.Logout(context.Background())
		}
		signer.ClosePool(s.pool, "hanami session ended") // no-op when the pool is shared
	}()
}
