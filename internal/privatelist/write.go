package privatelist

import (
	"context"
	"encoding/json"
	"strings"

	"hanami/internal/nostrfetch"

	"github.com/nbd-wtf/go-nostr"
)

// FetchEvent returns the raw private-list event (d="private") for a pubkey, so a
// writer can preserve its tags and inspect its encryption mode. nil if absent.
func FetchEvent(ctx context.Context, pool *nostr.SimplePool, relays []string, pubkey string) *nostr.Event {
	if pool == nil || len(relays) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, replaceableTimeout)
	defer cancel()
	// Newest-wins: rewriting the list off a stale version would silently resurrect
	// deleted or drop recently-added private files.
	return nostrfetch.NewestReplaceable(ctx, pool, relays, nostr.Filter{
		Kinds:   []int{PrivateListKind},
		Authors: []string{pubkey},
		Tags:    nostr.TagMap{"d": []string{"private"}},
	})
}

// RemoveEntry returns the list without the entry for sha, plus the removed entry
// (nil if it wasn't present) so the caller can clean up its encrypted blob.
func RemoveEntry(list PrivateList, sha string) (PrivateList, *PrivateEntry) {
	sha = strings.ToLower(sha)
	var removed *PrivateEntry
	kept := make([]PrivateEntry, 0, len(list.Entries))
	for i := range list.Entries {
		if list.Entries[i].SHA256 == sha {
			e := list.Entries[i]
			removed = &e
			continue
		}
		kept = append(kept, list.Entries[i])
	}
	return PrivateList{Entries: kept}, removed
}

// AddEntry inserts e into the list, replacing any existing entry with the same
// sha (a re-upload). Returns the updated list.
func AddEntry(list PrivateList, e PrivateEntry) PrivateList {
	e.SHA256 = strings.ToLower(e.SHA256)
	out := make([]PrivateEntry, 0, len(list.Entries)+1)
	replaced := false
	for _, cur := range list.Entries {
		if cur.SHA256 == e.SHA256 {
			out = append(out, e)
			replaced = true
			continue
		}
		out = append(out, cur)
	}
	if !replaced {
		out = append(out, e)
	}
	return PrivateList{Entries: out}
}

// Serialize renders a decrypted list back to the version-1 payload JSON, ready
// to re-encrypt. It reconstructs the same wire shape the parser reads, so the
// list stays interoperable with the Bloom client.
func Serialize(list PrivateList) (string, error) {
	p := rawPayload{Version: 1, Entries: make([]rawEntry, 0, len(list.Entries))}
	for _, e := range list.Entries {
		r := rawEntry{SHA256: e.SHA256, Servers: e.Servers}
		if r.Servers == nil {
			r.Servers = []string{}
		}
		if e.Encryption != nil {
			r.Encryption = &rawEnc{Algorithm: e.Encryption.Algorithm, Key: e.Encryption.Key, IV: e.Encryption.IV}
		}
		r.Metadata = &rawMeta{Name: e.Name, Type: e.Type, Size: e.Size, FolderPath: e.FolderPath}
		p.Entries = append(p.Entries, r)
	}
	b, err := json.Marshal(p)
	return string(b), err
}

// ReencryptEnvelope re-encrypts a plaintext payload under an existing passphrase
// envelope's salt/iteration count (a fresh IV is generated). Used to rewrite a
// passphrase-locked list after an edit.
func ReencryptEnvelope(plaintext, existingContent string, passKey []byte) (string, error) {
	env, _, err := ParseEnvelope(existingContent)
	if err != nil {
		return "", err
	}
	// Re-seal in place, preserving the envelope's KDF version + params (v2 PBKDF2
	// or v3 Argon2id). passKey was derived from those same params, so re-deriving
	// as a different version would corrupt the list.
	return ResealEnvelope(env, plaintext, passKey)
}
