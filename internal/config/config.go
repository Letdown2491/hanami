// Package config loads hanami's server configuration: where to listen, where to
// store blobs, and the trusted group of member npubs whose signed uploads the
// Blossom server accepts. TOML, matching torii and the rest of the ecosystem.
package config

import (
	"fmt"
	"os"

	"github.com/BurntSushi/toml"
	"github.com/nbd-wtf/go-nostr/nip19"
)

// Config is the hanami server configuration.
type Config struct {
	ListenAddr       string   `toml:"listen_addr"`        // e.g. "127.0.0.1:8787"
	DataDir          string   `toml:"data_dir"`           // blob + index root
	ServiceURL       string   `toml:"service_url"`        // public URL advertised in descriptors
	Members          []string `toml:"members"`            // trusted group, npub1...
	AllowPublicReads bool     `toml:"allow_public_reads"` // if false, GET is member-gated too
	RedundancyTarget int      `toml:"redundancy_target"`  // durability: keep each file on ≥N locations
	ScrubIntervalMin int      `toml:"scrub_interval_min"` // background durability scrub interval (0 = off)
	AllowedHosts     []string `toml:"allowed_hosts"`      // extra Host-header values to accept (anti-DNS-rebinding); the ServiceURL host, localhost, and any IP literal are always allowed
	OwnerNpub        string   `toml:"owner_npub"`         // the single operator allowed to sign into the dashboard; also an implicit member
	TrustedProxies   []string `toml:"trusted_proxies"`    // CIDRs/IPs whose X-Forwarded-* headers are honored (e.g. a local Caddy)
	MaxBlobSize      int64    `toml:"max_blob_size"`      // per-upload byte cap (also the per-upload memory ceiling: the server buffers the whole blob to hash it); 0 = default

	memberPubkeys map[string]bool // decoded from Members (+ owner)
	ownerPubkey   string          // decoded from OwnerNpub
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

	cfg.memberPubkeys = map[string]bool{}
	for _, m := range cfg.Members {
		prefix, value, err := nip19.Decode(m)
		if err != nil || prefix != "npub" {
			return nil, fmt.Errorf("config: %q is not a valid npub: %v", m, err)
		}
		pk, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("config: npub %q did not decode to a pubkey", m)
		}
		cfg.memberPubkeys[pk] = true
	}

	// The owner is the sole dashboard operator, and implicitly a member (so they
	// can store to their own built-in server).
	if cfg.OwnerNpub != "" {
		prefix, value, err := nip19.Decode(cfg.OwnerNpub)
		if err != nil || prefix != "npub" {
			return nil, fmt.Errorf("config: owner_npub %q is not a valid npub: %v", cfg.OwnerNpub, err)
		}
		pk, _ := value.(string)
		cfg.ownerPubkey = pk
		cfg.memberPubkeys[pk] = true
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
	return cfg, nil
}

// IsMember reports whether a pubkey (hex) belongs to the trusted group.
func (c *Config) IsMember(pubkey string) bool { return c.memberPubkeys[pubkey] }

// OwnerPubkey returns the owner's hex pubkey and whether one is configured.
func (c *Config) OwnerPubkey() (string, bool) { return c.ownerPubkey, c.ownerPubkey != "" }

// IsOwner reports whether a pubkey (hex) is the configured dashboard owner. When
// no owner is set, no one is the owner (the dashboard can't be signed into),
// callers treat "no owner configured" as a setup state.
func (c *Config) IsOwner(pubkey string) bool { return c.ownerPubkey != "" && pubkey == c.ownerPubkey }

// MemberCount is the number of configured members.
func (c *Config) MemberCount() int { return len(c.memberPubkeys) }
