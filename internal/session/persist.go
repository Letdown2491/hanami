package session

import (
	"encoding/json"
	"os"
	"path/filepath"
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
}

// NewFileStore stores the session at path.
func NewFileStore(path string) *FileStore { return &FileStore{path: path} }

// SaveAll atomically writes the set of persisted sessions as a JSON array.
func (f *FileStore) SaveAll(ps []Persisted) error {
	if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(ps, "", "  ")
	if err != nil {
		return err
	}
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.path)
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
