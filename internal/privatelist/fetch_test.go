package privatelist

import (
	"context"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/signer"
)

// Decode a NIP-44 self-encrypted private list using a real signer — the bunker/
// local-key path. Encrypt-to-self then decode must recover the entries.
func TestDecodeNIP44SelfEncrypted(t *testing.T) {
	sk := nostr.GeneratePrivateKey()
	pk, _ := nostr.GetPublicKey(sk)
	sgn, _ := signer.NewLocal(sk)
	ctx := context.Background()

	payload := `{"version":1,"entries":[{"sha256":"DEAD","metadata":{"name":"secret.pdf","size":42}}]}`
	ciphertext, err := sgn.NIP44Encrypt(ctx, pk, payload) // self-encrypt
	if err != nil {
		t.Fatal(err)
	}

	decrypt := func(peer, ct string) (string, error) { return sgn.NIP44Decrypt(ctx, peer, ct) }
	list := Decode(ciphertext, pk, decrypt, nil)

	if list.Locked {
		t.Fatal("self-encrypted list should decode, not lock")
	}
	if len(list.Entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(list.Entries))
	}
	e := list.Entries[0]
	if e.SHA256 != "dead" || e.Name != "secret.pdf" {
		t.Errorf("entry = %+v, want sha=dead name=secret.pdf", e)
	}
}

func TestDecodeReadOnlyStaysLocked(t *testing.T) {
	// No decrypt func (read-only npub) → cannot open a NIP-44 list.
	list := Decode("someopaquenip44payload", "aa", nil, nil)
	if !list.Locked {
		t.Error("read-only decode should report locked")
	}
}

func TestDecodePassphraseEnvelopeLocksWithoutKey(t *testing.T) {
	env := `{"v":2,"kdf":"PBKDF2-SHA256","iter":1,"salt":"AA==","iv":"AA==","data":"AA=="}`
	list := Decode(env, "aa", nil, nil)
	if !list.Locked {
		t.Error("passphrase envelope should report locked without a passKey")
	}
}

// Unlock derives the key from the passphrase; Decode then opens the list.
func TestUnlockThenDecodePassphraseList(t *testing.T) {
	key, err := Unlock(goldenEnvelope, goldenPassphrase)
	if err != nil {
		t.Fatalf("Unlock: %v", err)
	}
	list := Decode(goldenEnvelope, "aa", nil, key)
	if list.Locked || len(list.Entries) != 1 {
		t.Fatalf("unlocked decode = %+v, want 1 entry unlocked", list)
	}
	if list.Entries[0].Name != "secret.pdf" {
		t.Errorf("entry name = %q, want secret.pdf", list.Entries[0].Name)
	}
}

func TestUnlockWrongPassphrase(t *testing.T) {
	if _, err := Unlock(goldenEnvelope, "wrong"); err == nil {
		t.Error("wrong passphrase should error")
	}
}

func TestUnlockNonPassphraseList(t *testing.T) {
	if _, err := Unlock("plainnip44", "x"); err == nil {
		t.Error("unlocking a non-passphrase list should error")
	}
}
