// Package signer abstracts the one signing capability the client half depends
// on: producing signed Nostr events (for BUD-11 Blossom auth and publishing)
// and NIP-44 encrypt/decrypt (for the self-encrypted private list).
//
// Two implementations satisfy Signer:
//   - LocalSigner holds a secret key directly (simplest, for a daemon that
//     keeps its own key).
//   - BunkerSigner (bunker.go) relays to a remote NIP-46 signer — the keyless
//     path, where the nsec never touches this process.
//
// Methods take a context because a bunker signature is a network round-trip
// that must be cancelable; LocalSigner ignores it.
package signer

import (
	"context"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip44"
)

// Signer is the capability the client needs to act on behalf of a user.
type Signer interface {
	// PublicKey is the user's hex public key.
	PublicKey() string
	// SignEvent fills in the event's PubKey, ID, and Sig in place.
	SignEvent(ctx context.Context, ev *nostr.Event) error
	// NIP44Encrypt encrypts plaintext to peer (hex pubkey).
	NIP44Encrypt(ctx context.Context, peer, plaintext string) (string, error)
	// NIP44Decrypt decrypts ciphertext from peer (hex pubkey).
	NIP44Decrypt(ctx context.Context, peer, ciphertext string) (string, error)
}

// LocalSigner signs with a locally-held secret key.
type LocalSigner struct {
	sk string
	pk string
}

// NewLocal builds a LocalSigner from a hex secret key.
func NewLocal(secretKeyHex string) (*LocalSigner, error) {
	pk, err := nostr.GetPublicKey(secretKeyHex)
	if err != nil {
		return nil, err
	}
	return &LocalSigner{sk: secretKeyHex, pk: pk}, nil
}

func (l *LocalSigner) PublicKey() string { return l.pk }

// SignEvent computes PubKey, ID, and Sig from the secret key. go-nostr's Sign
// sets PubKey before hashing, so the id binds the correct author.
func (l *LocalSigner) SignEvent(_ context.Context, ev *nostr.Event) error {
	return ev.Sign(l.sk)
}

func (l *LocalSigner) NIP44Encrypt(_ context.Context, peer, plaintext string) (string, error) {
	ck, err := nip44.GenerateConversationKey(peer, l.sk)
	if err != nil {
		return "", err
	}
	return nip44.Encrypt(plaintext, ck)
}

func (l *LocalSigner) NIP44Decrypt(_ context.Context, peer, ciphertext string) (string, error) {
	ck, err := nip44.GenerateConversationKey(peer, l.sk)
	if err != nil {
		return "", err
	}
	return nip44.Decrypt(ciphertext, ck)
}
