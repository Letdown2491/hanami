package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"
)

func TestNormalizeSecKey(t *testing.T) {
	sk := nostr.GeneratePrivateKey() // 64-char hex
	nsec, err := nip19.EncodePrivateKey(sk)
	if err != nil {
		t.Fatal(err)
	}
	// An nsec (even padded with whitespace) normalizes to its hex form.
	if got, err := normalizeSecKey("  " + nsec + "\n"); err != nil || got != sk {
		t.Errorf("nsec → %q, %v; want %q", got, err, sk)
	}
	// Raw hex passes through unchanged.
	if got, err := normalizeSecKey(sk); err != nil || got != sk {
		t.Errorf("hex passthrough → %q, %v; want %q", got, err, sk)
	}
	// A malformed nsec is a clear error, not a silent bad key.
	if _, err := normalizeSecKey("nsec1notreal"); err == nil {
		t.Error("invalid nsec should error")
	}
}

// writeCfg writes a config.toml (with a fresh data_dir) and returns its path.
func writeCfg(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")
	full := "data_dir = \"" + filepath.ToSlash(dir) + "\"\n" + body
	if err := os.WriteFile(p, []byte(full), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func npub(t *testing.T) (pk, np string) {
	t.Helper()
	pk, _ = nostr.GetPublicKey(nostr.GeneratePrivateKey())
	np, _ = nip19.EncodePublicKey(pk)
	return
}

// A missing config file is not fatal; the daemon boots on defaults.
func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "does-not-exist.toml"))
	if err != nil {
		t.Fatalf("missing file should not error: %v", err)
	}
	if cfg.ListenAddr != "127.0.0.1:8787" {
		t.Errorf("default listen = %q", cfg.ListenAddr)
	}
	if !cfg.AllowPublicReads {
		t.Error("AllowPublicReads should default true")
	}
	if cfg.RedundancyTarget != 3 {
		t.Errorf("redundancy default = %d, want 3", cfg.RedundancyTarget)
	}
	if cfg.MaxBlobSize != 100_000_000 {
		t.Errorf("max_blob_size default = %d", cfg.MaxBlobSize)
	}
	if cfg.MaxConcurrentUploads != 8 {
		t.Errorf("max_concurrent_uploads default = %d", cfg.MaxConcurrentUploads)
	}
}

// A valid owner + members whitelist loads and is queryable.
func TestLoadValidOwnerAndMembers(t *testing.T) {
	opk, onpub := npub(t)
	mpk, mnpub := npub(t)
	cfg, err := Load(writeCfg(t, "owner_npub = \""+onpub+"\"\nmembers = [\""+mnpub+"\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.IsOwner(opk) {
		t.Error("owner npub not recognized")
	}
	if !cfg.IsMember(opk) || !cfg.IsMember(mpk) {
		t.Error("owner + member should both be members")
	}
	if cfg.MemberCount() != 2 {
		t.Errorf("member count = %d, want 2", cfg.MemberCount())
	}
}

// Malformed npubs are fatal at load, so the operator finds out immediately rather
// than running a server that silently rejects everyone.
func TestLoadBadNpubsAreFatal(t *testing.T) {
	if _, err := Load(writeCfg(t, "owner_npub = \"npub1notvalid\"\n")); err == nil {
		t.Error("a malformed owner_npub must be fatal")
	}
	if _, err := Load(writeCfg(t, "members = [\"not-an-npub\"]\n")); err == nil {
		t.Error("a malformed member npub must be fatal")
	}
}

// Out-of-range numeric settings clamp to sane defaults rather than misbehaving.
func TestLoadClampsNegatives(t *testing.T) {
	cfg, err := Load(writeCfg(t, "redundancy_target = -1\nmax_blob_size = -5\nmax_concurrent_uploads = -2\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RedundancyTarget != 3 {
		t.Errorf("redundancy clamp = %d, want 3", cfg.RedundancyTarget)
	}
	if cfg.MaxBlobSize != 100_000_000 {
		t.Errorf("blob-size clamp = %d", cfg.MaxBlobSize)
	}
	if cfg.MaxConcurrentUploads != 8 {
		t.Errorf("concurrency clamp = %d", cfg.MaxConcurrentUploads)
	}
}

// Malformed TOML is a hard error (not silently ignored).
func TestLoadMalformedTOML(t *testing.T) {
	if _, err := Load(writeCfg(t, "garbage = = [[[ not toml\n")); err == nil {
		t.Error("malformed TOML should error")
	}
}

// Nil-safe accessors: a Config built without Load (as in handler tests) rejects
// everyone rather than panicking.
func TestNilSafeAccessors(t *testing.T) {
	var c Config
	if c.IsMember("x") || c.IsOwner("x") || c.MemberCount() != 0 {
		t.Error("a Config with no members store must read as empty, fail-closed")
	}
	if _, ok := c.OwnerPubkey(); ok {
		t.Error("no owner without a members store")
	}
}

func TestSecurityWarnings(t *testing.T) {
	cases := []struct {
		name   string
		listen string
		url    string
		procs  []string
		want   int // number of warnings
	}{
		{"loopback ip", "127.0.0.1:8787", "https://x.example", nil, 0},
		{"localhost", "localhost:8787", "http://localhost:8787", nil, 0},
		{"ipv6 loopback", "[::1]:8787", "http://x", nil, 0},
		{"public bind plaintext", "0.0.0.0:8787", "http://x.example", nil, 1},
		{"public bind https no proxy", "0.0.0.0:8787", "https://x.example", nil, 1},
		{"public bind https with proxy", "0.0.0.0:8787", "https://x.example", []string{"10.0.0.1"}, 0},
		{"routable ip plaintext", "203.0.113.5:8787", "http://x.example", nil, 1},
		{"all-interfaces v6", "[::]:8787", "http://x", nil, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &Config{ListenAddr: tc.listen, ServiceURL: tc.url, TrustedProxies: tc.procs}
			if got := len(c.SecurityWarnings()); got != tc.want {
				t.Errorf("SecurityWarnings()=%d, want %d: %v", got, tc.want, c.SecurityWarnings())
			}
		})
	}
}
