package privatelist

import (
	"testing"
)

// Golden envelope produced by Node's WebCrypto — the exact PBKDF2-SHA256 →
// AES-256-GCM path that locked existing users' private lists. Decrypting it in
// Go proves the passphrase envelope ports byte-for-byte. Mirrors the crypto in
// src/nostr/privateList.ts.
const (
	goldenPassphrase = "correct horse battery staple 🐴"
	goldenEnvelope   = `{"v":2,"kdf":"PBKDF2-SHA256","iter":100000,"salt":"c2FsdF8xMjM0X2FiY2Rl","iv":"EBESExQVFhcYGRob","data":"W4Qf/hto98oGZAa0ulXjcxzYbc/o4Pcc5W0QYq2prfdxJLm7W3RuZCoU09NcoWys8V7nueqO88fN6sX60nEW2CSJpkvsvNgw3SxeAgGr3+kCGhhTRoaZe5XkrScpCQ=="}`
	goldenPlaintext  = `{"version":1,"entries":[{"sha256":"abc123","metadata":{"name":"secret.pdf"}}]}`
)

func TestIsPassphraseEnvelope(t *testing.T) {
	if !IsPassphraseEnvelope(goldenEnvelope) {
		t.Error("golden envelope should be recognized as a passphrase envelope")
	}
	if IsPassphraseEnvelope(`{"just":"json"}`) {
		t.Error("arbitrary JSON must not be recognized as a passphrase envelope")
	}
	if IsPassphraseEnvelope("bar+base64+nip44+content") {
		t.Error("non-JSON content must not be recognized as a passphrase envelope")
	}
}

func TestDecryptGoldenEnvelope(t *testing.T) {
	_, salt, err := ParseEnvelope(goldenEnvelope)
	if err != nil {
		t.Fatalf("parse envelope: %v", err)
	}
	key, err := DeriveKey(goldenPassphrase, salt, 100000)
	if err != nil {
		t.Fatalf("derive key: %v", err)
	}
	got, err := DecryptEnvelope(goldenEnvelope, key)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if got != goldenPlaintext {
		t.Fatalf("plaintext mismatch:\n got %q\nwant %q", got, goldenPlaintext)
	}
}

func TestWrongPassphraseRejected(t *testing.T) {
	_, salt, _ := ParseEnvelope(goldenEnvelope)
	key, _ := DeriveKey("wrong passphrase", salt, 100000)
	if _, err := DecryptEnvelope(goldenEnvelope, key); err == nil {
		t.Fatal("wrong passphrase must be rejected by the GCM tag check")
	}
}

func TestEnvelopeRoundTrip(t *testing.T) {
	_, salt, _ := ParseEnvelope(goldenEnvelope)
	key, _ := DeriveKey(goldenPassphrase, salt, 100000)
	// Re-encrypt with a fresh IV, then decrypt back — proves encrypt/decrypt
	// symmetry independent of the golden ciphertext.
	env, err := EncryptEnvelope(goldenPlaintext, key, salt, 100000)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if !IsPassphraseEnvelope(env) {
		t.Fatal("re-encrypted output is not a valid passphrase envelope")
	}
	back, err := DecryptEnvelope(env, key)
	if err != nil {
		t.Fatalf("decrypt round-trip: %v", err)
	}
	if back != goldenPlaintext {
		t.Fatalf("round-trip mismatch:\n got %q\nwant %q", back, goldenPlaintext)
	}
}

func TestParseDecryptedPayload(t *testing.T) {
	list := ParsePayload(goldenPlaintext)
	if list.Locked {
		t.Error("parsed list should be unlocked")
	}
	if len(list.Entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(list.Entries))
	}
	e := list.Entries[0]
	if e.SHA256 != "abc123" {
		t.Errorf("sha256 = %q, want abc123 (lowercased)", e.SHA256)
	}
	if e.Name != "secret.pdf" {
		t.Errorf("name = %q, want secret.pdf", e.Name)
	}
}

func TestParsePayloadRejectsWrongVersion(t *testing.T) {
	list := ParsePayload(`{"version":2,"entries":[{"sha256":"x"}]}`)
	if len(list.Entries) != 0 {
		t.Errorf("version 2 payload should yield no entries, got %d", len(list.Entries))
	}
}
