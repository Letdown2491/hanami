package dashboard

import (
	"context"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/blossom"
	"hanami/internal/drive"
	"hanami/internal/peers"
	"hanami/internal/signer"
)

// acceptableVaultEvent gates every foreign event before it is durably vaulted
// (F21): vaulted kind, within the per-event size cap, signature verifies.
func TestAcceptableVaultEvent(t *testing.T) {
	sgn, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	sign := func(kind int, content string) *nostr.Event {
		ev := &nostr.Event{Kind: kind, CreatedAt: 100, Tags: nostr.Tags{{"d", "x"}}, Content: content}
		if err := sgn.SignEvent(context.Background(), ev); err != nil {
			t.Fatal(err)
		}
		return ev
	}

	if !acceptableVaultEvent(sign(drive.NodeKind, "small")) {
		t.Error("a small, signed drive node must be acceptable")
	}
	if acceptableVaultEvent(sign(drive.NodeKind, strings.Repeat("x", maxVaultedEventContent+1))) {
		t.Error("an oversized event must be rejected before it is vaulted")
	}
	if acceptableVaultEvent(sign(1, "small")) {
		t.Error("a non-vaulted kind must be rejected")
	}
	if acceptableVaultEvent(nil) {
		t.Error("nil must be rejected")
	}
	tampered := sign(drive.NodeKind, "orig")
	tampered.Content = "tampered-after-signing"
	if acceptableVaultEvent(tampered) {
		t.Error("a tampered event must fail the signature check")
	}
}

// keepLocal must bound an authorized PEER by its peer quota, not MemberQuota (F16):
// MemberQuota returns 0 (unlimited) for a non-member, so /mirror previously let a
// peer bypass its backup quota entirely.
func TestKeepLocalPeerQuota(t *testing.T) {
	ownerPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)
	d, _ := ownerMemberDash(t, ownerNpub)

	peerPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	peerNpub, _ := nip19.EncodePublicKey(peerPK)
	if _, err := d.cfg.PeerStore().Add(peers.Peer{Npub: peerNpub, URL: "http://p.local", Quota: 100}); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	body := make([]byte, 200) // over the peer's 100-byte quota
	peerSha := blossom.SHA256Hex(body)

	if err := d.keepLocal(ctx, peerPK, peerSha, "", "application/octet-stream", body); err != errQuotaExceeded {
		t.Errorf("peer over its quota: got %v, want errQuotaExceeded", err)
	}
	// The owner (a member, unlimited quota) is not bounded by the peer cap.
	ownerBody := make([]byte, 300)
	if err := d.keepLocal(ctx, ownerPK, blossom.SHA256Hex(ownerBody), "", "application/octet-stream", ownerBody); err != nil {
		t.Errorf("a member with an unlimited quota should store: got %v", err)
	}
}

// The aggregate peer-backup ceiling (F17, peer_backup_total) bounds a peer even
// when its per-peer quota is unlimited, across distinct blobs.
func TestKeepLocalAggregatePeerCap(t *testing.T) {
	ownerPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)
	d, _ := ownerMemberDash(t, ownerNpub)

	peerPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	peerNpub, _ := nip19.EncodePublicKey(peerPK)
	if _, err := d.cfg.PeerStore().Add(peers.Peer{Npub: peerNpub, URL: "http://p.local"}); err != nil { // per-peer quota unlimited
		t.Fatal(err)
	}
	d.cfg.PeerBackupTotal = 100 // aggregate ceiling across all peers

	ctx := context.Background()
	body1 := make([]byte, 60)
	if err := d.keepLocal(ctx, peerPK, blossom.SHA256Hex(body1), "", "application/octet-stream", body1); err != nil {
		t.Fatalf("first 60 bytes are under the 100-byte aggregate cap: got %v", err)
	}
	body2 := make([]byte, 60)
	body2[0] = 1 // distinct content -> distinct sha, new bytes
	if err := d.keepLocal(ctx, peerPK, blossom.SHA256Hex(body2), "", "application/octet-stream", body2); err != errQuotaExceeded {
		t.Errorf("60+60 exceeds the 100-byte aggregate cap: got %v, want errQuotaExceeded", err)
	}
}
