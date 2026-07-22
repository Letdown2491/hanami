// Package peers holds a hanami instance's federation peers: other hanami/Blossom
// instances, kept OUT of the public kind:10063 server list. A peer is identified
// by its node npub and/or its URL, capturing both directions of a backup
// relationship:
//
//	URL  — where THIS instance backs up TO (outbound; shows backup status).
//	Npub — the node key whose backups this instance ACCEPTS (inbound; authorizes
//	       that instance's signed uploads, so peer keys never touch the member list).
//
// The list is config-seeded and persisted: `[[peers]]` entries in config.toml are
// pinned (present + not UI-removable); peers added in the UI persist to peers.json.
package peers

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/nbd-wtf/go-nostr/nip19"
)

// Peer is one federation peer (another instance). At least one of URL / Npub is
// set; a peer can be outbound-only (URL), inbound-only (Npub), or both.
type Peer struct {
	URL    string `json:"url,omitempty" toml:"url"`     // absolute http(s) base URL we back up to
	Npub   string `json:"npub,omitempty" toml:"npub"`   // node key whose backups we accept
	Name   string `json:"name,omitempty" toml:"name"`   // optional display name
	Quota  int64  `json:"quota,omitempty" toml:"quota"` // per-peer inbound-backup cap in bytes; 0 = use the global default
	Pinned bool   `json:"-" toml:"-"`                   // seeded from config: present, not UI-removable
	hex    string // cached hex pubkey of Npub; set by clean(), not persisted
}

// Key is the peer's stable identity for dedup/lookup: its URL when it has one,
// else its npub. (A valid peer always has at least one.)
func (p Peer) Key() string {
	if p.URL != "" {
		return p.URL
	}
	if p.Npub != "" {
		return "npub:" + p.Npub
	}
	return ""
}

// Pubkey is the peer's node key as hex ("" if it has no/invalid npub). Cached, so
// the upload-auth path doesn't re-decode the npub on every check.
func (p Peer) Pubkey() string { return p.hex }

// same reports whether p refers to the same peer as q: a shared URL or npub. Used
// to dedup across the identity split (a peer can be added by URL then by npub, or
// vice versa) instead of only its Key().
func same(p, q Peer) bool {
	return (p.URL != "" && p.URL == q.URL) || (p.Npub != "" && p.Npub == q.Npub)
}

func matchIndex(list []Peer, p Peer) int {
	for i := range list {
		if same(list[i], p) {
			return i
		}
	}
	return -1
}

// Store is the mutable, JSON-persisted peer list. peers.json holds only the
// UI-managed peers; pinned config peers are merged in memory on Open.
type Store struct {
	mu     sync.Mutex
	path   string // peers.json; "" = in-memory only (tests)
	ui     []Peer // persisted, UI-added (non-pinned)
	pinned []Peer // seeded from config this run
}

// Open loads peers.json and merges the config seed. A seed entry pins that peer
// (present + not UI-removable); on a key collision the config entry wins.
func Open(path string, seed []Peer) (*Store, error) {
	s := &Store{path: path}
	if path != "" {
		if b, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(b, &s.ui)
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	for _, p := range seed {
		if p = clean(p); p.Key() != "" && matchIndex(s.pinned, p) < 0 {
			p.Pinned = true
			s.pinned = append(s.pinned, p)
		}
	}
	// Keep UI entries that are valid and not already covered by a pinned/earlier
	// one. A UI entry matching a pinned peer defers to config (config wins), but
	// lets the pinned peer absorb a url/npub the config entry lacks, so no data is
	// lost on a partial collision.
	kept := s.ui[:0]
	for _, p := range s.ui {
		if p = clean(p); p.Key() == "" {
			continue
		}
		if i := matchIndex(s.pinned, p); i >= 0 {
			if s.pinned[i].URL == "" && p.URL != "" {
				s.pinned[i].URL = p.URL
			}
			if s.pinned[i].Npub == "" && p.Npub != "" {
				s.pinned[i].Npub, s.pinned[i].hex = p.Npub, p.hex
			}
			continue
		}
		if matchIndex(kept, p) >= 0 {
			continue
		}
		p.Pinned = false
		kept = append(kept, p)
	}
	s.ui = kept
	return s, nil
}

// List returns the effective peer set (config-pinned first, then UI-added).
func (s *Store) List() []Peer {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Peer, 0, len(s.pinned)+len(s.ui))
	out = append(out, s.pinned...)
	out = append(out, s.ui...)
	return out
}

// Pubkeys returns the hex node keys of every authorized peer (those with a valid
// npub), for aggregate peer-backup accounting.
func (s *Store) Pubkeys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.pinned)+len(s.ui))
	for _, p := range s.pinned {
		if p.hex != "" {
			out = append(out, p.hex)
		}
	}
	for _, p := range s.ui {
		if p.hex != "" {
			out = append(out, p.hex)
		}
	}
	return out
}

// Add inserts or updates a UI peer (upsert by key). If the key already exists it
// merges the provided name/npub (config-pinned peers are left untouched). Returns
// the key, or "" if the input was empty/invalid.
func (s *Store) Add(p Peer) (string, error) {
	p = clean(p)
	if p.Key() == "" {
		return "", nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := matchIndex(s.pinned, p); i >= 0 {
		return s.pinned[i].Key(), nil // config wins
	}
	if i := matchIndex(s.ui, p); i >= 0 { // merge into the existing entry
		if p.Name != "" {
			s.ui[i].Name = p.Name
		}
		if p.URL != "" {
			s.ui[i].URL = p.URL
		}
		if p.Npub != "" {
			s.ui[i].Npub, s.ui[i].hex = p.Npub, p.hex
		}
		if p.Quota > 0 {
			s.ui[i].Quota = p.Quota
		}
		return s.ui[i].Key(), s.saveLocked()
	}
	s.ui = append(s.ui, p)
	return p.Key(), s.saveLocked()
}

// Remove drops a UI peer by key. Pinned (config) peers can't be removed.
func (s *Store) Remove(key string) error {
	return s.mutate(key, func(i int) { s.ui = append(s.ui[:i], s.ui[i+1:]...) })
}

// SetName updates a UI peer's display name (no-op on pinned/unknown).
func (s *Store) SetName(key, name string) error {
	return s.mutate(key, func(i int) { s.ui[i].Name = strings.TrimSpace(name) })
}

// SetQuota sets a UI peer's per-peer inbound-backup cap in bytes (0 = use the
// global default). No-op on pinned/unknown.
func (s *Store) SetQuota(key string, bytes int64) error {
	if bytes < 0 {
		bytes = 0
	}
	return s.mutate(key, func(i int) { s.ui[i].Quota = bytes })
}

// QuotaFor returns the per-peer quota (bytes) for the peer with this node key, or
// 0 if it has none/isn't found (caller falls back to the global default).
func (s *Store) QuotaFor(hexPubkey string) int64 {
	if hexPubkey == "" {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.pinned {
		if p.hex == hexPubkey {
			return p.Quota
		}
	}
	for _, p := range s.ui {
		if p.hex == hexPubkey {
			return p.Quota
		}
	}
	return 0
}

func (s *Store) mutate(key string, fn func(i int)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.ui {
		if s.ui[i].Key() == key {
			fn(i)
			return s.saveLocked()
		}
	}
	return nil
}

// AuthorizedPubkey reports whether hexPubkey is the node key of any configured
// peer, so that instance's signed backup uploads are accepted (inbound auth).
func (s *Store) AuthorizedPubkey(hexPubkey string) bool {
	if hexPubkey == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.pinned {
		if p.hex != "" && p.hex == hexPubkey {
			return true
		}
	}
	for _, p := range s.ui {
		if p.hex != "" && p.hex == hexPubkey {
			return true
		}
	}
	return false
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(s.ui, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// clean normalizes a peer's URL + npub, caches the decoded hex pubkey, and trims
// the name (dropping invalid bits).
func clean(p Peer) Peer {
	p.URL = Normalize(p.URL)
	p.Npub = NormalizeNpub(p.Npub)
	p.hex = pubkeyOf(p.Npub)
	p.Name = strings.TrimSpace(p.Name)
	return p
}

// Normalize validates and tidies a peer URL to scheme://host[/path], trimming a
// trailing slash. Returns "" for anything that isn't an http(s) URL with a host.
// (A bare host is assumed https, matching the server-URL convention.)
func Normalize(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/")
}

// NormalizeNpub returns a valid npub1… unchanged (trimmed), or "" if it isn't a
// decodable public key.
func NormalizeNpub(raw string) string {
	raw = strings.TrimSpace(raw)
	if pubkeyOf(raw) != "" {
		return raw
	}
	return ""
}

// pubkeyOf decodes an npub to its hex pubkey, or "" if it isn't a valid npub.
func pubkeyOf(npub string) string {
	if npub == "" {
		return ""
	}
	if pfx, v, err := nip19.Decode(npub); err == nil && pfx == "npub" {
		if pk, ok := v.(string); ok {
			return pk
		}
	}
	return ""
}
