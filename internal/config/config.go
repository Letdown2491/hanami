// Package config loads hanami's server configuration: where to listen, where to
// store blobs, and the trusted group of member npubs whose signed uploads the
// Blossom server accepts. TOML, matching torii and the rest of the ecosystem.
package config

import (
	"fmt"
	"os"
	"path/filepath"

	"sync/atomic"

	"github.com/BurntSushi/toml"

	"hanami/internal/members"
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
	AllowedHosts            []string `toml:"allowed_hosts"`              // extra Host-header values to accept (anti-DNS-rebinding); the ServiceURL host, localhost, and any IP literal are always allowed
	OwnerNpub               string   `toml:"owner_npub"`                 // the single operator allowed to sign into the dashboard; also an implicit member
	TrustedProxies          []string `toml:"trusted_proxies"`            // CIDRs/IPs whose X-Forwarded-* headers are honored (e.g. a local Caddy)
	MaxBlobSize             int64    `toml:"max_blob_size"`              // per-upload byte cap (also the per-upload memory ceiling: the server buffers the whole blob to hash it); 0 = default
	MaxConcurrentUploads    int      `toml:"max_concurrent_uploads"`     // cap on simultaneous in-flight blob ingestions; peak memory is roughly this times max_blob_size, so tune down on small hosts; 0 = default
	RestrictServersToPublic bool     `toml:"restrict_servers_to_public"` // public instances: reject member server URLs that point at loopback/LAN/CGNAT (SSRF hardening); false (default) suits a self-hosted LAN/Tailscale setup

	members    *members.Store       // mutable, persisted whitelist (seeded from Members + OwnerNpub)
	publicRead atomic.Pointer[bool] // runtime override of AllowPublicReads (nil = use the field); settings toggle, persisted by the dashboard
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
		cfg.MaxBlobSize = 100 << 20 // 100 MiB
	}
	if cfg.MaxConcurrentUploads <= 0 {
		cfg.MaxConcurrentUploads = 8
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

	// The whitelist is mutable + persisted; config seeds it on first run. Opening
	// also validates the configured owner_npub and members npubs.
	mstore, err := members.Open(filepath.Join(cfg.DataDir, "members.db"), cfg.OwnerNpub, cfg.Members)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	cfg.members = mstore
	return cfg, nil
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

// AddMember whitelists an npub (owner admin action).
func (c *Config) AddMember(npub string) error {
	if c.members == nil {
		return fmt.Errorf("membership store unavailable")
	}
	_, err := c.members.Add(npub)
	return err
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
