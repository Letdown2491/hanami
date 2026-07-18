package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/config"
)

// A [[peers]] npub authorizes that node key for inbound backups WITHOUT making it
// a member — the exact distinction the Blossom upload gate (IsMember ||
// IsAuthorizedPeer) relies on. Also confirms the toml `npub` field is parsed.
func TestPeerNpubAuthorizesButIsNotMember(t *testing.T) {
	dir := t.TempDir()
	peerPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	peerNpub, _ := nip19.EncodePublicKey(peerPK)
	ownerPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)

	toml := "data_dir = \"" + dir + "\"\n" +
		"owner_npub = \"" + ownerNpub + "\"\n\n" +
		"[[peers]]\nnpub = \"" + peerNpub + "\"\nname = \"backup source\"\n"
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}

	if !cfg.IsAuthorizedPeer(peerPK) {
		t.Error("a [[peers]] npub must be an authorized peer key")
	}
	if cfg.IsMember(peerPK) {
		t.Error("a peer key must NOT be a member")
	}
	// The owner is a member but not a peer key; a random key is neither.
	if !cfg.IsMember(ownerPK) {
		t.Error("owner should be a member")
	}
	if cfg.IsAuthorizedPeer(ownerPK) {
		t.Error("owner is not a peer node key")
	}
	other, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	if cfg.IsAuthorizedPeer(other) || cfg.IsMember(other) {
		t.Error("an unrelated key must be neither member nor authorized peer")
	}
}

// A per-peer quota overrides the global peer_quota default; a peer without one
// falls back to it. Also confirms the toml `peer_quota` + per-peer `quota` parse.
func TestPeerQuotaResolution(t *testing.T) {
	const gib = 1 << 30
	dir := t.TempDir()
	capped, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	cappedNpub, _ := nip19.EncodePublicKey(capped)
	defaulted, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	defaultedNpub, _ := nip19.EncodePublicKey(defaulted)
	owner, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	ownerNpub, _ := nip19.EncodePublicKey(owner)

	toml := "data_dir = \"" + dir + "\"\n" +
		"owner_npub = \"" + ownerNpub + "\"\n" +
		"peer_quota = 2147483648\n\n" + // 2 GiB global default
		"[[peers]]\nnpub = \"" + cappedNpub + "\"\nquota = 5368709120\n\n" + // 5 GiB per-peer
		"[[peers]]\nnpub = \"" + defaultedNpub + "\"\n"
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.PeerQuotaFor(capped); got != 5*gib {
		t.Errorf("per-peer quota = %d, want %d (5 GiB, overrides the default)", got, 5*gib)
	}
	if got := cfg.PeerQuotaFor(defaulted); got != 2*gib {
		t.Errorf("fallback quota = %d, want %d (2 GiB global default)", got, 2*gib)
	}
}
