package session

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Persisted is the on-disk sign-in state, written so a restart keeps the user
// signed in. For a bunker session it stores the ephemeral client key and the
// bunker URL — enough to reconnect without re-approval; the user's nsec is never
// here. For read-only it stores just the pubkey.
type Persisted struct {
	Kind   string `json:"kind"` // "bunker" | "npub"
	Pubkey string `json:"pubkey"`
	// ClientSecretHex is the NIP-46 client key. It is NOT the user's nsec, but it
	// is a durable bearer credential: with it (plus BunkerURL) anyone can resume a
	// signing session without bunker re-approval. It is protected only by file
	// permissions (0600 file, 0700 dir — see FileStore), so treat this file as
	// key-equivalent: don't back it up to untrusted storage; rotate by
	// re-approving the bunker if it may have leaked.
	ClientSecretHex string `json:"client_secret_hex,omitempty"`
	BunkerURL       string `json:"bunker_url,omitempty"`
	// Token is the session cookie value, persisted so a restart (or bunker
	// auto-reconnect) keeps the operator's existing browser cookie valid.
	Token string `json:"token,omitempty"`
}

// FileStore persists the session to a JSON file.
type FileStore struct {
	path string
}

// NewFileStore stores the session at path.
func NewFileStore(path string) *FileStore { return &FileStore{path: path} }

// Save atomically writes the persisted session.
func (f *FileStore) Save(p Persisted) error {
	if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.path)
}

// Load reads the persisted session, or (nil, nil) if none exists.
func (f *FileStore) Load() (*Persisted, error) {
	data, err := os.ReadFile(f.path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p Persisted
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// Clear removes the persisted session.
func (f *FileStore) Clear() error {
	err := os.Remove(f.path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
