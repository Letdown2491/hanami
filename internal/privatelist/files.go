package privatelist

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/nbd-wtf/go-nostr"
)

// FileKind is the addressable per-file "private file reference" event defined in
// docs/private-files.md, one event per encrypted file, replacing the legacy
// single kind:30000 list. PROVISIONAL: pending a reserved kind number.
const FileKind = 30064

// FetchFileEvents returns the pubkey's current private-file reference events:
// the newest event per d-tag with NIP-09 (kind:5) deletions applied client-side
// (relays don't reliably honour addressable deletions). Events are NOT decrypted
// here, DecodeFileEvent does that per event, so callers can cache by event ID
// and avoid re-decrypting unchanged files (each decrypt is a bunker round-trip).
func FetchFileEvents(ctx context.Context, pool *nostr.SimplePool, relays []string, pubkey string) []*nostr.Event {
	if pool == nil || len(relays) == 0 {
		return nil
	}
	// Bound the read like FetchEvent/FetchRaw do: a NIP-65 relay that connects but
	// never sends EOSE would otherwise hang FetchMany (and the whole render, since
	// this runs on every load) indefinitely. On timeout we return whatever the
	// responsive relays already delivered.
	ctx, cancel := context.WithTimeout(ctx, replaceableTimeout)
	defer cancel()
	var files, deletions []*nostr.Event
	for ie := range pool.FetchMany(ctx, relays, nostr.Filter{
		Kinds:   []int{FileKind, 5},
		Authors: []string{pubkey},
	}) {
		if ie.Event.Kind == 5 {
			deletions = append(deletions, ie.Event)
		} else {
			files = append(files, ie.Event)
		}
	}
	return assembleFiles(files, deletions, pubkey, FileKind)
}

// assembleFiles returns the newest event per d-tag for the given addressable
// kind, with NIP-09 (kind:5) deletions applied client-side. Shared by the
// private (kind:30064) and public (kind:30065) reference-event twins.
func assembleFiles(files, deletions []*nostr.Event, pubkey string, kind int) []*nostr.Event {
	// Latest deletion time per file address (kind:pubkey:d).
	deletedAt := map[string]int64{}
	prefix := fmt.Sprintf("%d:%s:", kind, pubkey)
	for _, del := range deletions {
		for _, t := range del.Tags {
			if len(t) >= 2 && t[0] == "a" && strings.HasPrefix(t[1], prefix) {
				if int64(del.CreatedAt) > deletedAt[t[1]] {
					deletedAt[t[1]] = int64(del.CreatedAt)
				}
			}
		}
	}
	// Newest event per d-tag.
	newest := map[string]*nostr.Event{}
	for _, ev := range files {
		d := firstTag(ev.Tags, "d")
		if d == "" {
			continue
		}
		if prev, ok := newest[d]; !ok || ev.CreatedAt > prev.CreatedAt {
			newest[d] = ev
		}
	}
	out := make([]*nostr.Event, 0, len(newest))
	for d, ev := range newest {
		if delT, ok := deletedAt[prefix+d]; ok && delT >= int64(ev.CreatedAt) {
			continue // deleted at or after the newest version
		}
		out = append(out, ev)
	}
	return out
}

// DecodeFileEvent NIP-44-decrypts one reference event and decodes its payload
// into a PrivateEntry, the same shape as a legacy list entry, so the two
// formats merge transparently. hex key/nonce are re-encoded to base64 so the
// existing AES-GCM serve path (privblob.DecryptB64) is unchanged. Returns nil on
// a decrypt/parse failure or a missing blob address.
func DecodeFileEvent(ev *nostr.Event, pubkey string, decrypt DecryptFunc) *PrivateEntry {
	if decrypt == nil {
		return nil
	}
	plain, err := decrypt(pubkey, ev.Content)
	if err != nil {
		return nil
	}
	var tags [][]string
	if json.Unmarshal([]byte(plain), &tags) != nil {
		return nil
	}
	e := &PrivateEntry{}
	for _, t := range tags {
		if len(t) < 2 {
			continue
		}
		switch t[0] {
		case "x":
			e.SHA256 = strings.ToLower(t[1])
		case "m":
			e.Type = t[1]
		case "name":
			e.Name = t[1]
		case "size":
			if n, err := strconv.ParseInt(t[1], 10, 64); err == nil {
				e.Size = &n
			}
		case "ox":
			e.PlainSHA = strings.ToLower(t[1])
		case "dim":
			e.Dim = t[1]
		case "alt":
			e.Alt = t[1]
		case "folder":
			e.FolderPath = strings.Trim(t[1], "/")
		case "server":
			if t[1] != "" {
				e.Servers = append(e.Servers, t[1])
			}
		case "encryption-algorithm":
			e.ensureEnc().Algorithm = t[1]
		case "decryption-key":
			e.ensureEnc().Key = hexToB64(t[1])
		case "decryption-nonce":
			e.ensureEnc().IV = hexToB64(t[1])
		}
	}
	if e.SHA256 == "" || e.Encryption == nil || e.Encryption.Key == "" || e.Encryption.IV == "" {
		return nil
	}
	return e
}

func (e *PrivateEntry) ensureEnc() *Encryption {
	if e.Encryption == nil {
		e.Encryption = &Encryption{Algorithm: "aes-gcm"}
	}
	return e.Encryption
}

func hexToB64(h string) string {
	b, err := hex.DecodeString(strings.TrimSpace(h))
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(b)
}

func firstTag(tags nostr.Tags, name string) string {
	for _, t := range tags {
		if len(t) >= 2 && t[0] == name {
			return t[1]
		}
	}
	return ""
}
