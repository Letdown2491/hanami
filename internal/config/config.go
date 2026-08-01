// Package config loads hanami's server configuration: where to listen, where to
// store blobs, and the trusted group of member npubs whose signed uploads the
// Blossom server accepts. TOML, matching torii and the rest of the ecosystem.
package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"sync/atomic"

	"github.com/BurntSushi/toml"
	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/members"
	"hanami/internal/peers"
	"hanami/internal/signer"
)

// Config is the hanami server configuration.
type Config struct {
	ListenAddr              string   `toml:"listen_addr"`                // e.g. "127.0.0.1:8787"
	DataDir                 string   `toml:"data_dir"`                   // blob + index root
	ServiceURL              string   `toml:"service_url"`                // public URL advertised in descriptors
	Members                 []string `toml:"members"`                    // trusted group, npub1...
	AllowPublicReads        bool     `toml:"allow_public_reads"`         // if false, GET is member-gated too
	RedundancyTarget        int      `toml:"redundancy_target"`          // durability: keep each file on ≥N locations
	ScrubIntervalMin        int      `toml:"scrub_interval_min"`         // background durability scrub interval in minutes; 0/unset = default (keeps HEAD-verified placement fresh so counts are right without a manual repair); negative = disabled
	AllowedHosts            []string `toml:"allowed_hosts"`              // extra Host-header values to accept (anti-DNS-rebinding); the ServiceURL host, localhost, and any IP literal are always allowed. ALSO the BUD-11 token audience, see IsOwnName
	OwnerNpub               string   `toml:"owner_npub"`                 // the single operator allowed to sign into the dashboard; also an implicit member
	TrustedProxies          []string `toml:"trusted_proxies"`            // CIDRs/IPs whose X-Forwarded-* headers are honored (e.g. a local Caddy)
	MaxBlobSize             int64    `toml:"max_blob_size"`              // per-upload byte cap (also the per-upload memory ceiling: the server buffers the whole blob to hash it); 0 = default
	MaxConcurrentUploads    int      `toml:"max_concurrent_uploads"`     // cap on simultaneous in-flight blob ingestions; peak memory is roughly this times max_blob_size, so tune down on small hosts; 0 = default
	RequestTimeoutSec       int      `toml:"request_timeout_sec"`        // whole-request read+write deadline (seconds): a finite backstop against a slow client dribbling a body or draining a response when no reverse proxy bounds it. 0/unset = default (30 min, generous enough for a max-size upload/download on a slow link); negative = disabled (rely on the required reverse proxy). Header slowloris is bounded separately and always on.
	BootstrapRelays         []string `toml:"bootstrap_relays"`           // relays used ONLY to find a signed-in user's NIP-65 relay list (kind 10002); once found, reads go to the user's own relays. Empty = a built-in default. Set this to relays your host can actually reach that hold your relay list, so discovery doesn't depend on hardcoded relays that may be dead or unreachable from where hanami runs. A user's own persisted relays are reused after the first successful discovery.
	RestrictServersToPublic bool     `toml:"restrict_servers_to_public"` // public instances: reject member server URLs that point at loopback/LAN/CGNAT (SSRF hardening); false (default) suits a self-hosted LAN/Tailscale setup
	PeerQuota               int64    `toml:"peer_quota"`                 // per-peer default cap (bytes) on how much EACH authorized peer may back up here; 0 = unlimited. A per-peer quota (in [[peers]]) overrides it. NOTE: this is per-peer, so the total footprint scales with the peer count; use peer_backup_total for an aggregate ceiling.
	PeerBackupTotal         int64    `toml:"peer_backup_total"`          // aggregate cap (bytes) across ALL authorized peers' backups combined; 0 = no aggregate limit. Bounds the total disk peer backups can ever consume, regardless of how many peers are authorized.
	Nip11IconURL            string   `toml:"nip11_icon_url"`             // URL advertised as the relay icon in the public NIP-11 doc (relay-directory crawlers fetch THIS, so it defaults to a CDN, not your own server); unset = the hanami CDN default. Set it to your own CDN, or to your service_url+"/icon" if you accept the crawler traffic.
	Nip11BannerURL          string   `toml:"nip11_banner_url"`           // URL advertised as the relay banner in NIP-11; unset = the hanami CDN default (keeps directory crawlers off your server)
	Nip11Contact            string   `toml:"nip11_contact"`              // administrative contact advertised in NIP-11 (an email, a mailto:/https: URI, an npub); unset = the owner's npub, which is already public in the doc's pubkey field

	Peers []peers.Peer `toml:"peers"` // federation peers ([[peers]]); config-seeded, out of kind:10063 — see internal/peers

	members     *members.Store       // mutable, persisted whitelist (seeded from Members + OwnerNpub)
	peerStore   *peers.Store         // mutable, persisted peer list (seeded from Peers)
	instanceKey *signer.LocalSigner  // hanami's own node key (persisted in the data dir), signs background peer backup
	publicRead  atomic.Pointer[bool] // runtime override of AllowPublicReads (nil = use the field); settings toggle, persisted by the dashboard
}

// Load reads the config file. A missing file is not fatal, hanami boots on
// defaults (and warns that no members means every upload is rejected).
func Load(path string) (*Config, error) {
	cfg := &Config{
		ListenAddr:       "127.0.0.1:8787",
		DataDir:          ".data",
		AllowPublicReads: true,
		RedundancyTarget: 3,
	}
	switch _, err := toml.DecodeFile(path, cfg); {
	case os.IsNotExist(err):
		// defaults
	case err != nil:
		return nil, fmt.Errorf("config %s: %w", path, err)
	}

	if cfg.ServiceURL == "" {
		cfg.ServiceURL = "http://" + cfg.ListenAddr
	}
	if cfg.RedundancyTarget < 1 {
		cfg.RedundancyTarget = 3
	}
	if cfg.MaxBlobSize <= 0 {
		cfg.MaxBlobSize = 100_000_000 // 100 MB (decimal, matches the UI)
	}
	if cfg.MaxConcurrentUploads <= 0 {
		cfg.MaxConcurrentUploads = 8
	}
	if cfg.RequestTimeoutSec == 0 {
		// 30 min: bounds a stuck slow-body/slow-read connection to a finite window while
		// still accommodating a max-size (~200 MB) upload or download on a slow link. No
		// handler streams a long-lived response, so this is safe. The required reverse
		// proxy should set a tighter bound; negative disables this in-process backstop.
		cfg.RequestTimeoutSec = 1800
	}
	// Background scrub keeps the HEAD-verified placement overlay fresh, so sidebar
	// and durability counts stay correct on their own (a server's /list under-
	// reports, so without this the counts drift until a manual repair). Default on;
	// a negative interval disables it.
	switch {
	case cfg.ScrubIntervalMin == 0:
		cfg.ScrubIntervalMin = 180 // 3h; comfortably inside the 6h overlay TTL
	case cfg.ScrubIntervalMin < 0:
		cfg.ScrubIntervalMin = 0 // explicit opt-out
	}

	// Harden the data dir before opening any store under it: it holds the node key,
	// the session store, and the SQLite databases (members/eventvault/blob index)
	// plus their -wal/-shm sidecars. MkdirAll only sets the mode on dirs it creates,
	// so chmod an already-existing (possibly loosely-permissioned volume-mounted) dir
	// down to 0700 too, so no other local user can read the stores regardless of each
	// file's own mode.
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return nil, fmt.Errorf("config: data dir: %w", err)
	}
	_ = os.Chmod(cfg.DataDir, 0o700)

	// The whitelist is mutable + persisted; config seeds it on first run. Opening
	// also validates the configured owner_npub and members npubs.
	mstore, err := members.Open(filepath.Join(cfg.DataDir, "members.db"), cfg.OwnerNpub, cfg.Members)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	cfg.members = mstore

	// Federation peers: config `[[peers]]` seeds a persisted, UI-editable store
	// (peers.json). Kept entirely separate from the public kind:10063 server list.
	pstore, err := peers.Open(filepath.Join(cfg.DataDir, "peers.json"), cfg.Peers)
	if err != nil {
		return nil, fmt.Errorf("config: peers: %w", err)
	}
	cfg.peerStore = pstore

	// The node key is hanami's own identity for signing background peer backup,
	// so replication runs without the user's session signer. Generated + persisted
	// on first run.
	ikey, err := loadInstanceKey(cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("config: instance key: %w", err)
	}
	cfg.instanceKey = ikey
	return cfg, nil
}

// isLoopbackListen reports whether listen_addr binds a loopback-only interface, so
// connections arrive through a local reverse proxy (the secure default), rather than a
// public/LAN interface (0.0.0.0, ::, or a routable IP) that faces the network directly.
func isLoopbackListen(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	host = strings.Trim(host, "[]")
	switch strings.ToLower(host) {
	case "localhost":
		return true
	case "", "0.0.0.0", "::":
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// SecurityWarnings returns operator-facing warnings about a risky-but-not-fatal
// configuration: serving over plaintext, or an https deployment whose proxy hanami won't
// trust. It is empty for the recommended setup (bind 127.0.0.1 behind a local TLS reverse
// proxy), and for any loopback bind (hanami auto-trusts a loopback proxy, so cookies and
// X-Forwarded-Proto are handled correctly there). Advisory only; hanami still boots.
func (c *Config) SecurityWarnings() []string {
	var warns []string
	if !isLoopbackListen(c.ListenAddr) {
		https := strings.HasPrefix(strings.ToLower(c.ServiceURL), "https://")
		switch {
		case !https:
			warns = append(warns, fmt.Sprintf("listen_addr %q is a non-loopback interface and service_url is not https://: "+
				"the dashboard is served over plaintext HTTP, so session cookies and NIP-46 signer tokens travel "+
				"unencrypted. Terminate TLS with a reverse proxy, bind listen_addr to 127.0.0.1 and proxy to it, "+
				"before exposing hanami to a network.", c.ListenAddr))
		case len(c.TrustedProxies) == 0:
			warns = append(warns, fmt.Sprintf("listen_addr %q is a non-loopback interface with an https service_url but no "+
				"trusted_proxies: hanami only auto-trusts a loopback proxy, so a proxy on another host won't have its "+
				"X-Forwarded-Proto honored and session cookies won't be marked Secure. Add your reverse proxy's address "+
				"to trusted_proxies, or bind 127.0.0.1 and proxy to it.", c.ListenAddr))
		}
	}
	// An authorized peer that has neither a per-peer quota nor an aggregate ceiling
	// can fill this host's disk. Warn only when a genuinely unbounded peer exists.
	if c.PeerBackupTotal <= 0 && c.peerStore != nil {
		for _, pk := range c.peerStore.Pubkeys() {
			if c.PeerQuotaFor(pk) <= 0 {
				warns = append(warns, "one or more authorized peers can back up here without any quota: neither "+
					"peer_backup_total (an aggregate cap across all peers) nor a per-peer peer_quota is set, so an "+
					"authorized peer could fill this host's disk. Set peer_backup_total and/or peer_quota.")
				break
			}
		}
	}
	return warns
}

// loadInstanceKey loads, or on first run generates and persists, hanami's own
// node keypair. Written as a hex secret key (0600, in the data dir); a
// hand-supplied key may be either hex or a bech32 nsec, so pasting an nsec in
// (e.g. to reuse an identity as the node key, or for FIPS) just works.
func loadInstanceKey(dir string) (*signer.LocalSigner, error) {
	path := filepath.Join(dir, "instance_key")
	if b, err := os.ReadFile(path); err == nil {
		hexKey, err := normalizeSecKey(string(b))
		if err != nil {
			return nil, fmt.Errorf("instance_key: %w", err)
		}
		return signer.NewLocal(hexKey)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	sk := nostr.GeneratePrivateKey()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(sk), 0o600); err != nil {
		return nil, err
	}
	return signer.NewLocal(sk)
}

// normalizeSecKey accepts a secret key as raw hex or a bech32 nsec and returns
// the hex form, so an operator can drop either into data/instance_key.
func normalizeSecKey(s string) (string, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "nsec1") {
		prefix, val, err := nip19.Decode(s)
		if err != nil || prefix != "nsec" {
			return "", fmt.Errorf("not a valid nsec")
		}
		hexKey, _ := val.(string)
		return hexKey, nil
	}
	return s, nil
}

// PeerStore returns the mutable, persisted federation-peer list.
func (c *Config) PeerStore() *peers.Store { return c.peerStore }

// Close releases the config-owned durable store (the members DB), checkpointing its WAL
// on close so a cleanly-stopped data_dir is safe to back up with a cold copy. The peer
// list is a plain JSON file with no WAL, so it needs no close. Called at shutdown.
func (c *Config) Close() error {
	if c != nil && c.members != nil {
		return c.members.Close()
	}
	return nil
}

// InstanceSigner is hanami's node signer (a locally-held key) for signing
// background peer backup without a user session. Nil on a Config built without
// Load (tests).
func (c *Config) InstanceSigner() signer.Signer {
	if c == nil || c.instanceKey == nil {
		return nil
	}
	return c.instanceKey
}

// InstanceNpub is the bech32 npub of the node identity, surfaced in Settings so
// the operator can whitelist it as a member on a backup peer.
func (c *Config) InstanceNpub() string {
	if c == nil || c.instanceKey == nil {
		return ""
	}
	np, _ := nip19.EncodePublicKey(c.instanceKey.PublicKey())
	return np
}

// IsOwnName reports whether host (a bare lowercase hostname, already stripped of
// any port) is a name that identifies THIS instance. It is the token-audience
// question, deliberately NOT the same as hostGuard's Host-admission question:
// hostGuard blanket-admits any IP literal and any `.fips` name because neither is
// a DNS-rebinding vector, but admitting a Host says nothing about whose server a
// signed token was meant for. Feeding hostGuard's wildcards into the audience
// would let an attacker who advertises a Blossom server by IP or `.fips` name
// replay a member's tokens here under a matching Host header.
//
// The set is: localhost, the service_url host, every allowed_hosts entry, and
// this node's own mesh name (<npub>.fips). Callers additionally accept an IP
// literal that is one of this machine's own bound addresses, which covers a peer
// dialing a Tailscale or LAN address without configuration; a NAT'd instance
// dialed at its public IP needs that IP in allowed_hosts.
func (c *Config) IsOwnName(host string) bool {
	if c == nil || host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	if u, err := url.Parse(c.ServiceURL); err == nil && u.Hostname() != "" &&
		strings.EqualFold(u.Hostname(), host) {
		return true
	}
	for _, h := range c.AllowedHosts {
		if strings.EqualFold(strings.TrimSpace(h), host) {
			return true
		}
	}
	if np := c.InstanceNpub(); np != "" && strings.EqualFold(np+".fips", host) {
		return true
	}
	return false
}

// AllowPublicReadsNow is the runtime-effective public-read policy: the settings
// toggle when set, otherwise the config-file seed. Read on the GET /<sha> hot
// path and for display; a Config literal without a toggle falls back to the field.
func (c *Config) AllowPublicReadsNow() bool {
	if c == nil {
		return false
	}
	if p := c.publicRead.Load(); p != nil {
		return *p
	}
	return c.AllowPublicReads
}

// SetAllowPublicReads flips the runtime public-read policy. The dashboard
// persists it so the choice survives a restart.
func (c *Config) SetAllowPublicReads(v bool) { c.publicRead.Store(&v) }

// PublicReadOverride returns the runtime override of allow_public_reads and
// whether one has actually been set (vs. falling back to the config-file field).
// The dashboard persists the value only when set, so toggling an unrelated
// setting can't silently freeze the config default into a sticky override.
func (c *Config) PublicReadOverride() (bool, bool) {
	if c == nil {
		return false, false
	}
	if p := c.publicRead.Load(); p != nil {
		return *p, true
	}
	return false, false
}

// IsMember reports whether a pubkey (hex) is whitelisted. Nil-safe so a Config
// literal built without Load (tests) reads as "no members".
func (c *Config) IsMember(pubkey string) bool { return c.members != nil && c.members.IsMember(pubkey) }

// IsAuthorizedPeer reports whether a pubkey (hex) is a configured peer's node key,
// so that instance's signed backup uploads are accepted. This is the inbound side
// of federation, kept separate from the human member whitelist: a peer is a
// machine identity that may write backups, not a user who signs in.
func (c *Config) IsAuthorizedPeer(pubkey string) bool {
	return c != nil && c.peerStore != nil && c.peerStore.AuthorizedPubkey(pubkey)
}

// IsMemberOrPeer reports whether a pubkey (hex) is a wire principal: a
// whitelisted member or an authorized peer node key. The single predicate every
// Blossom-wire gate uses, so the two halves can't drift.
func (c *Config) IsMemberOrPeer(pubkey string) bool {
	return c.IsMember(pubkey) || c.IsAuthorizedPeer(pubkey)
}

// PeerQuotaFor is the effective inbound-backup cap (bytes) for an authorized peer:
// its per-peer quota when set, else the global peer_quota default (0 = unlimited).
func (c *Config) PeerQuotaFor(pubkey string) int64 {
	if c == nil {
		return 0
	}
	if c.peerStore != nil {
		if q := c.peerStore.QuotaFor(pubkey); q > 0 {
			return q
		}
	}
	return c.PeerQuota
}

// PeerPubkeys returns the hex node keys of all authorized peers, for the
// aggregate peer-backup cap (peer_backup_total).
func (c *Config) PeerPubkeys() []string {
	if c == nil || c.peerStore == nil {
		return nil
	}
	return c.peerStore.Pubkeys()
}

// OwnerPubkey returns the owner's hex pubkey and whether one is configured.
func (c *Config) OwnerPubkey() (string, bool) {
	if c.members == nil {
		return "", false
	}
	return c.members.OwnerPubkey()
}

// IsOwner reports whether a pubkey (hex) is the instance owner. When no owner is
// set, no one is the owner, callers treat that as a setup state.
func (c *Config) IsOwner(pubkey string) bool { return c.members != nil && c.members.IsOwner(pubkey) }

// MemberCount is the number of whitelisted members.
func (c *Config) MemberCount() int {
	if c.members == nil {
		return 0
	}
	return c.members.Count()
}

// AddMember whitelists an npub with an optional display name and returns the new
// member's hex pubkey, so the caller can apply a starting quota without
// re-decoding the npub.
func (c *Config) AddMember(npub, name string) (string, error) {
	if c.members == nil {
		return "", fmt.Errorf("membership store unavailable")
	}
	m, err := c.members.Add(npub, name)
	if err != nil {
		return "", err
	}
	return m.Pubkey, nil
}

// SetMemberName sets a member's display label ("" clears it).
func (c *Config) SetMemberName(pubkey, name string) error {
	if c.members == nil {
		return nil
	}
	return c.members.SetName(pubkey, name)
}

// RemoveMember drops a member by pubkey (owner admin action); the owner can't be removed.
func (c *Config) RemoveMember(pubkey string) error {
	if c.members == nil {
		return nil
	}
	return c.members.Remove(pubkey)
}

// MemberList returns the whitelist for the admin UI.
func (c *Config) MemberList() []members.Member {
	if c.members == nil {
		return nil
	}
	return c.members.List()
}

// SetMemberQuota sets a member's byte quota (0 = unlimited).
func (c *Config) SetMemberQuota(pubkey string, quota int64) error {
	if c.members == nil {
		return nil
	}
	return c.members.SetQuota(pubkey, quota)
}

// MemberQuota returns a member's byte quota (0 = unlimited).
func (c *Config) MemberQuota(pubkey string) int64 {
	if c.members == nil {
		return 0
	}
	return c.members.Quota(pubkey)
}

// QuotaFor resolves the byte quota for a principal (0 = unlimited): a member's own quota,
// or an authorized peer's backup quota. The single home for the member-vs-peer rule, so the
// wire /upload path and the dashboard upload funnels can't drift apart on it.
func (c *Config) QuotaFor(pubkey string) int64 {
	if c.IsMember(pubkey) {
		return c.MemberQuota(pubkey)
	}
	return c.PeerQuotaFor(pubkey)
}
