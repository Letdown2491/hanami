package privatelist

import (
	"context"
	"fmt"
	"time"

	"github.com/nbd-wtf/go-nostr"
)

// PrivateListKind is the NIP-51 list kind; the private library is the one with
// d="private".
const PrivateListKind = 30000

// replaceableTimeout bounds a newest-wins replaceable fetch (waits for reachable
// relays to EOSE, so only unreachable ones cost the full window).
const replaceableTimeout = 8 * time.Second

// newestReplaceable fetches a replaceable event from all relays and returns the
// one with the highest created_at (NIP-01 newest-wins), instead of whichever relay
// answers first (as QuerySingle does), which can be a superseded version. On the
// list-rewrite path a stale version winning would silently resurrect deleted or
// drop recently-added entries, so newest-wins is a correctness requirement here.
func newestReplaceable(ctx context.Context, pool *nostr.SimplePool, relays []string, filter nostr.Filter) *nostr.Event {
	var newest *nostr.Event
	pool.FetchManyReplaceable(ctx, relays, filter).Range(func(_ nostr.ReplaceableKey, ev *nostr.Event) bool {
		if ev != nil && (newest == nil || ev.CreatedAt > newest.CreatedAt) {
			newest = ev
		}
		return true
	})
	return newest
}

// DecryptFunc decrypts NIP-44 self-encrypted content (peer == own pubkey). It's
// the signer's NIP44Decrypt; nil for a read-only session (which can't decrypt).
type DecryptFunc func(peer, ciphertext string) (string, error)

// FetchRaw returns the raw (still-encrypted) private-list content for a pubkey.
func FetchRaw(ctx context.Context, pool *nostr.SimplePool, relays []string, pubkey string) string {
	if len(relays) == 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, replaceableTimeout)
	defer cancel()
	ev := newestReplaceable(ctx, pool, relays, nostr.Filter{
		Kinds:   []int{PrivateListKind},
		Authors: []string{pubkey},
		Tags:    nostr.TagMap{"d": []string{"private"}},
	})
	if ev == nil {
		return ""
	}
	return ev.Content
}

// Fetch reads and decodes the pubkey's encrypted private library. A NIP-44
// self-encrypted list is opened via decrypt; a passphrase-locked list is opened
// with passKey when the session has unlocked it (else it reports locked). Ports
// the fetch half of src/nostr/privateList.ts.
func Fetch(ctx context.Context, pool *nostr.SimplePool, relays []string, pubkey string, decrypt DecryptFunc, passKey []byte) PrivateList {
	content := FetchRaw(ctx, pool, relays, pubkey)
	if content == "" {
		return PrivateList{}
	}
	return Decode(content, pubkey, decrypt, passKey)
}

// Decode turns private-list event content into entries. Pure and testable.
// Passphrase envelopes need passKey (from an unlock); NIP-44 content needs
// decrypt (a signer). Missing the relevant key reports locked.
func Decode(content, pubkey string, decrypt DecryptFunc, passKey []byte) PrivateList {
	if IsPassphraseEnvelope(content) {
		if passKey == nil {
			return PrivateList{Locked: true}
		}
		plain, err := DecryptEnvelope(content, passKey)
		if err != nil {
			return PrivateList{Locked: true}
		}
		return ParsePayload(plain)
	}
	if decrypt == nil {
		return PrivateList{Locked: true}
	}
	plain, err := decrypt(pubkey, content)
	if err != nil {
		return PrivateList{Locked: true}
	}
	return ParsePayload(plain)
}

// Unlock derives and validates the passphrase key for a passphrase-locked list,
// returning the AES key to cache for the session. Ports unlockPrivateList.
func Unlock(content, passphrase string) ([]byte, error) {
	if !IsPassphraseEnvelope(content) {
		return nil, fmt.Errorf("private list is not passphrase-locked")
	}
	env, salt, err := ParseEnvelope(content)
	if err != nil {
		return nil, err
	}
	key, err := deriveEnvelopeKey(env, passphrase, salt)
	if err != nil {
		return nil, err
	}
	if _, err := DecryptEnvelope(content, key); err != nil {
		return nil, fmt.Errorf("incorrect passphrase")
	}
	return key, nil
}
