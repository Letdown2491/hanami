// Package appdata stores per-user application data as NIP-78 application-data
// events (kind 30078), one replaceable event per concern (a d-tag namespace),
// with each payload NIP-44-encrypted to the user themselves so relays only ever
// see opaque ciphertext. It generalizes the earlier servernames package (a single
// plaintext map) into a namespaced, encrypted document store: prefs, server names,
// pinned favorites, and the encrypted-drive key each live under their own d tag,
// so changing one never rewrites another.
//
// Crypto is injected (EncryptFunc / DecryptFunc) rather than imported, so the
// package stays free of the signer: the dashboard wires in the session signer's
// NIP-44 self-encrypt/decrypt (peer == the user's own pubkey), the same pattern
// privatelist uses. Events are returned unsigned; the caller signs and publishes.
package appdata

import (
	"encoding/json"
	"fmt"

	"github.com/nbd-wtf/go-nostr"
)

const (
	// Kind is NIP-78 arbitrary application data.
	Kind = 30078

	// Namespaces: one replaceable event per concern, addressed by its d tag.
	NSPrefs       = "hanami/prefs"        // browsing prefs (view, sort, thumbs, ...)
	NSServerNames = "hanami/server-names" // Blossom server display names
	NSPins        = "hanami/pins"         // pinned favorite files/folders
	NSDriveKey    = "hanami/drive-key"    // the encrypted-drive key, wrapped to self
	NSMigrated    = "hanami/migrated"     // Bloom->drive migration-complete marker
)

// EncryptFunc encrypts plaintext to the user themselves (NIP-44-to-self): the
// signer's NIP44Encrypt bound to peer == own pubkey.
type EncryptFunc func(plaintext string) (string, error)

// DecryptFunc is the inverse (NIP-44 self-decrypt); nil for a read-only session,
// which cannot decrypt app data.
type DecryptFunc func(ciphertext string) (string, error)

// Event marshals payload to JSON, encrypts it, and returns the replaceable
// kind:30078 event for namespace ns (its d tag). The event is unsigned; the
// caller signs and publishes it. A nil enc, a marshal error, or an encrypt error
// is returned.
func Event(ns string, enc EncryptFunc, payload any) (nostr.Event, error) {
	if enc == nil {
		return nostr.Event{}, fmt.Errorf("appdata: no encrypt function (read-only session)")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nostr.Event{}, fmt.Errorf("appdata: marshal %s: %w", ns, err)
	}
	ct, err := enc(string(raw))
	if err != nil {
		return nostr.Event{}, fmt.Errorf("appdata: encrypt %s: %w", ns, err)
	}
	return nostr.Event{
		Kind:    Kind,
		Tags:    nostr.Tags{{"d", ns}, {"client", "hanami"}},
		Content: ct,
	}, nil
}

// Parse decrypts ev's content and unmarshals the JSON into out. It's a no-op for a
// nil event (returns nil, leaving out at its caller-set default), so an absent
// app-data entry yields defaults. A nil dec, a decrypt error, or an unmarshal
// error is returned.
func Parse(ev *nostr.Event, dec DecryptFunc, out any) error {
	if ev == nil {
		return nil
	}
	if dec == nil {
		return fmt.Errorf("appdata: no decrypt function (read-only session)")
	}
	pt, err := dec(ev.Content)
	if err != nil {
		return fmt.Errorf("appdata: decrypt: %w", err)
	}
	if err := json.Unmarshal([]byte(pt), out); err != nil {
		return fmt.Errorf("appdata: unmarshal: %w", err)
	}
	return nil
}
