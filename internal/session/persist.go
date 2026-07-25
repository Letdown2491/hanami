package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"hanami/internal/atomicfile"
)

// Persisted is the on-disk sign-in state, written so a restart keeps the user
// signed in. For a bunker session it stores the ephemeral client key and the
// bunker URL, enough to reconnect without re-approval; the user's nsec is never
// here. A NIP-07 session persists just the pubkey (the key lives in the browser).
type Persisted struct {
	// Kind is "bunker" or "nip07". ("npub" is a legacy read-only kind that is no
	// longer created; Restore drops any it finds.)
	Kind   string `json:"kind"`
	Pubkey string `json:"pubkey"`
	// ClientSecretHex is the NIP-46 client key. It is NOT the user's nsec, but it
	// is a durable bearer credential: with it (plus BunkerURL) anyone can resume a
	// signing session without bunker re-approval. It is protected only by file
	// permissions (0600 file, 0700 dir, see FileStore), so treat this file as
	// key-equivalent: don't back it up to untrusted storage; rotate by
	// re-approving the bunker if it may have leaked.
	ClientSecretHex string `json:"client_secret_hex,omitempty"`
	BunkerURL       string `json:"bunker_url,omitempty"`
	// Token is the session cookie value, persisted so a restart (or bunker
	// auto-reconnect) keeps the operator's existing browser cookie valid.
	Token string `json:"token,omitempty"`
	// FailedSince (unix seconds) is set when a bunker session's restore first fails
	// transiently, and cleared on a successful (re)connect. It bounds how long a
	// never-reconnecting bunker entry, which carries the key-equivalent client secret
	// above, is kept and retried before being dropped (see pendingMaxAge): an outage is
	// survived, an abandoned bunker doesn't leave a live credential on disk forever.
	FailedSince int64 `json:"failed_since,omitempty"`
	// Servers and Relays are the last successfully-discovered Blossom server list
	// (kind:10063) and relay list (kind:10002). Persisted so a restart restores them
	// immediately, before re-discovery runs, so a transient relay failure at startup
	// can't blank them (a blank server list makes durability look broken). Public data
	// published to relays, not sensitive.
	Servers []string `json:"servers,omitempty"`
	Relays  []string `json:"relays,omitempty"`
}

// FileStore persists the session to a JSON file.
type FileStore struct {
	path string
	mu   sync.Mutex // serializes SaveAll: discoverAsync now persists from one goroutine per session, so restore/sign-in bursts write concurrently
}

// NewFileStore stores the session at path.
func NewFileStore(path string) *FileStore { return &FileStore{path: path} }

// SaveAll atomically writes the set of persisted sessions as a JSON array. Concurrent
// callers are serialized (mu) and each writes to a UNIQUE temp file before the atomic
// rename, so two simultaneous saves can't interleave into a shared temp and corrupt the
// file (which would drop every session on the next startup).
func (f *FileStore) SaveAll(ps []Persisted) error {
	dir := filepath.Dir(f.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(ps, "", "  ")
	if err != nil {
		return err
	}
	// The mutex serializes writers so saves land in call order; atomicfile's unique temp
	// additionally guarantees no interleaving even if serialization is ever bypassed.
	f.mu.Lock()
	defer f.mu.Unlock()
	return atomicfile.WriteFile(f.path, data)
}

// LoadAll reads the persisted sessions, or (nil, nil) if none exist. It accepts
// both the current array form and the legacy single-object form (a file written
// before multi-session), so an existing sign-in survives the upgrade.
func (f *FileStore) LoadAll() ([]Persisted, error) {
	data, err := os.ReadFile(f.path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ps []Persisted
	if err := json.Unmarshal(data, &ps); err == nil {
		return ps, nil
	}
	var one Persisted // legacy single-object format
	if err := json.Unmarshal(data, &one); err != nil {
		return nil, err
	}
	return []Persisted{one}, nil
}

// Clear removes the persisted session.
func (f *FileStore) Clear() error {
	err := os.Remove(f.path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
