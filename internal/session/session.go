// Package session holds hanami's single-user sign-in state — the one in-memory
// session the daemon serves (matching the TypeScript daemon's model: one user,
// no cookies). A session is either read-only (an npub, no signer) or signing
// (a NIP-46 bunker). On connect it discovers the user's Blossom servers so the
// library can be assembled across them.
//
// Discovery is injected as a Discoverer so the networked relay lookup can be
// stubbed in tests; production wires it to the real NIP-65 / kind-10063 lookup.
package session

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/signer"
)

// CookieName is the session cookie that binds a browser to the active session.
// The daemon holds one session; the cookie proves the request is from the browser
// that signed in (so reaching the port isn't, by itself, authentication).
const CookieName = "hanami_session"

// newToken mints a random opaque session token.
func newToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Discoverer resolves a pubkey's Blossom servers and relays (networked).
type Discoverer func(ctx context.Context, pubkey string) (servers, relays []string)

// Session is the active sign-in.
type Session struct {
	Pubkey  string
	Signer  signer.Signer // nil for read-only npub sign-in
	Servers []string
	Relays  []string
	PassKey []byte // derived AES key for a passphrase-locked private list (in-memory only)
	Token   string // opaque cookie token binding a browser to this session
}

// CanUpload reports whether the session can sign (i.e. is not read-only).
func (s *Session) CanUpload() bool { return s != nil && s.Signer != nil }

// Manager owns the single current session.
type Manager struct {
	mu            sync.RWMutex
	current       *Session
	discover      Discoverer
	persist       *FileStore                    // optional
	discoveryDone chan struct{}                 // closed when the latest background discovery finishes
	browserSigner func(pubkey string) SignerAny // builds a NIP-07 browser-bridge signer (optional)
}

// SignerAny is the signer.Signer shape, declared structurally so the session
// package doesn't import the signer package (avoids an import cycle with the
// browser-signer bridge). Any *signer.LocalSigner / *browsersign.Signer fits.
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
	return &Manager{discover: discover}
}

// WithPersistence enables saving/restoring the session to disk.
func (m *Manager) WithPersistence(fs *FileStore) *Manager {
	m.persist = fs
	return m
}

func (m *Manager) save(p Persisted) {
	if m.persist != nil {
		_ = m.persist.Save(p)
	}
}

// Current returns a snapshot of the active session, or nil. It's a copy so
// callers can read Servers/Relays safely while background discovery updates them.
func (m *Manager) Current() *Session {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.current == nil {
		return nil
	}
	cp := *m.current
	cp.Servers = append([]string(nil), m.current.Servers...)
	cp.Relays = append([]string(nil), m.current.Relays...)
	cp.PassKey = append([]byte(nil), m.current.PassKey...)
	return &cp
}

// ForRequest returns a snapshot of the active session only when r carries the
// matching session cookie — the per-request authentication gate. A missing or
// mismatched cookie yields nil, even though a session exists server-side.
func (m *Manager) ForRequest(r *http.Request) *Session {
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return nil
	}
	m.mu.RLock()
	tok := ""
	if m.current != nil {
		tok = m.current.Token
	}
	m.mu.RUnlock()
	if tok == "" || subtle.ConstantTimeCompare([]byte(c.Value), []byte(tok)) != 1 {
		return nil
	}
	return m.Current()
}

// Token returns the current session's cookie token (for the sign-in handler to
// set the cookie). Empty when there's no session.
func (m *Manager) Token() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.current == nil {
		return ""
	}
	return m.current.Token
}

// SetPassKey caches the derived passphrase key on the current session (in memory
// only; cleared on disconnect). No-op if there's no session.
func (m *Manager) SetPassKey(key []byte) {
	m.mu.Lock()
	if m.current != nil {
		m.current.PassKey = key
	}
	m.mu.Unlock()
}

// SetServers replaces the current session's Blossom server list (after the user
// edits + republishes their kind:10063). No-op without a session.
func (m *Manager) SetServers(servers []string) {
	m.mu.Lock()
	if m.current != nil {
		m.current.Servers = append([]string(nil), servers...)
	}
	m.mu.Unlock()
}

// SetRelays replaces the current session's relay list (after a kind:10002 edit).
func (m *Manager) SetRelays(relays []string) {
	m.mu.Lock()
	if m.current != nil {
		m.current.Relays = append([]string(nil), relays...)
	}
	m.mu.Unlock()
}

// discoverAsync resolves the pubkey's servers in the background and folds them
// into the current session — so sign-in and startup never block on relays.
func (m *Manager) discoverAsync(pubkey string) {
	done := make(chan struct{})
	m.mu.Lock()
	m.discoveryDone = done
	m.mu.Unlock()
	go func() {
		defer close(done)
		// Detached context: the request that triggered sign-in may be long gone;
		// the discoverer bounds its own time.
		servers, relays := m.discover(context.Background(), pubkey)
		m.mu.Lock()
		if m.current != nil && m.current.Pubkey == pubkey {
			m.current.Servers = servers
			m.current.Relays = relays
		}
		m.mu.Unlock()
	}()
}

// WaitDiscovery blocks until the in-flight background discovery finishes. Mainly
// for tests and for callers that want a fully-resolved view before rendering.
func (m *Manager) WaitDiscovery() {
	m.mu.RLock()
	ch := m.discoveryDone
	m.mu.RUnlock()
	if ch != nil {
		<-ch
	}
}

// WaitDiscoveryFor waits up to d for background discovery to finish, then
// proceeds regardless. Used on sign-in so the library lands populated for
// reachable relays without hanging forever on dead ones.
func (m *Manager) WaitDiscoveryFor(d time.Duration) {
	m.mu.RLock()
	ch := m.discoveryDone
	m.mu.RUnlock()
	if ch == nil {
		return
	}
	select {
	case <-ch:
	case <-time.After(d):
	}
}

// Resync re-runs discovery for the current session (a manual refresh), blocking
// up to d for it to complete.
func (m *Manager) Resync(d time.Duration) {
	m.mu.RLock()
	s := m.current
	m.mu.RUnlock()
	if s == nil {
		return
	}
	m.discoverAsync(s.Pubkey)
	m.WaitDiscoveryFor(d)
}

// ConnectReadOnly signs in read-only from an npub: no signer, just a pubkey to
// browse (proves discovery + listing without any signing capability).
func (m *Manager) ConnectReadOnly(ctx context.Context, npub string) error {
	prefix, value, err := nip19.Decode(npub)
	if err != nil || prefix != "npub" {
		return fmt.Errorf("not a valid npub: %w", err)
	}
	pubkey, _ := value.(string)
	tok := newToken()
	m.set(&Session{Pubkey: pubkey, Token: tok})
	m.save(Persisted{Kind: "npub", Pubkey: pubkey, Token: tok})
	m.discoverAsync(pubkey) // servers resolve in the background
	return nil
}

// ConnectNIP07 signs in an authenticated identity from a verified NIP-98 event.
// There is no server-side signer (the key lives in the browser extension), so
// signing operations are done client-side; local built-in-server management
// works via the member check.
func (m *Manager) ConnectNIP07(ctx context.Context, pubkey string) {
	tok := newToken()
	m.set(&Session{Pubkey: pubkey, Signer: m.newBrowserSigner(pubkey), Token: tok})
	m.save(Persisted{Kind: "nip07", Pubkey: pubkey, Token: tok})
	m.discoverAsync(pubkey)
}

// ConnectBunker signs in with a NIP-46 bunker (full signing). clientSecretHex is
// an ephemeral client key; pool carries the encrypted RPC traffic.
func (m *Manager) ConnectBunker(ctx context.Context, clientSecretHex, bunkerURL string, pool *nostr.SimplePool) error {
	bs, err := signer.ConnectBunker(ctx, clientSecretHex, bunkerURL, pool)
	if err != nil {
		return err
	}
	tok := newToken()
	m.set(&Session{Pubkey: bs.PublicKey(), Signer: bs, Token: tok})
	m.save(Persisted{
		Kind:            "bunker",
		Pubkey:          bs.PublicKey(),
		ClientSecretHex: clientSecretHex,
		BunkerURL:       bunkerURL,
		Token:           tok,
	})
	m.discoverAsync(bs.PublicKey())
	return nil
}

// Restore rebuilds the session from disk on startup: a bunker session
// reconnects without re-approval; a read-only session re-resolves its servers.
// A restore failure clears the stale persisted state and returns the error.
func (m *Manager) Restore(ctx context.Context, pool *nostr.SimplePool) error {
	if m.persist == nil {
		return nil
	}
	p, err := m.persist.Load()
	if err != nil || p == nil {
		return err
	}
	switch p.Kind {
	case "nip07": // authenticated identity (client-side signer)
		if !nostr.IsValidPublicKey(p.Pubkey) {
			_ = m.persist.Clear()
			return fmt.Errorf("persisted pubkey is invalid")
		}
		m.set(&Session{Pubkey: p.Pubkey, Signer: m.newBrowserSigner(p.Pubkey), Token: p.Token})
		m.discoverAsync(p.Pubkey)
		return nil
	case "npub":
		// Legacy read-only sessions are no longer supported — clear it so the
		// user signs in with a real signer (bunker/NIP-07) instead of being
		// trapped signer-less (which makes every authed /list fail).
		_ = m.persist.Clear()
		return nil
	case "bunker":
		bs, rErr := signer.RestoreBunker(ctx, p.ClientSecretHex, p.BunkerURL, pool)
		if rErr != nil {
			_ = m.persist.Clear()
			return rErr
		}
		m.set(&Session{Pubkey: bs.PublicKey(), Signer: bs, Token: p.Token})
		m.discoverAsync(bs.PublicKey())
		return nil
	}
	return nil
}

// Adopt installs a pre-built session directly. Used for a local-key sign-in
// (an operator whose daemon holds its own key rather than a bunker) and in tests.
// A token is minted if the caller didn't set one, so the session is cookie-usable.
func (m *Manager) Adopt(s *Session) {
	if s != nil && s.Token == "" {
		s.Token = newToken()
	}
	m.set(s)
}

// Disconnect clears the session and any persisted state.
func (m *Manager) Disconnect() {
	m.set(nil)
	if m.persist != nil {
		_ = m.persist.Clear()
	}
}

func (m *Manager) set(s *Session) {
	m.mu.Lock()
	m.current = s
	m.mu.Unlock()
}
