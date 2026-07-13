package folders

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/nbd-wtf/go-nostr"
)

// Fetch reads a pubkey's bloom-folder lists from the given relays, keeping the
// newest event per folder and applying NIP-09 deletions (relays don't reliably
// honour deletions of addressable events, so hanami does it client-side).
// Ports fetchFolders from src/nostr/folders.ts. Networked; degrades to empty
// when relays is empty or unreachable.
func Fetch(ctx context.Context, pool *nostr.SimplePool, relays []string, pubkey string) []Folder {
	if len(relays) == 0 {
		return nil
	}
	var folderEvents, deletions []*nostr.Event
	for ie := range pool.FetchMany(ctx, relays, nostr.Filter{
		Kinds:   []int{FolderKind, 5},
		Authors: []string{pubkey},
	}) {
		if ie.Event.Kind == 5 {
			deletions = append(deletions, ie.Event)
		} else {
			folderEvents = append(folderEvents, ie.Event)
		}
	}
	return assemble(folderEvents, deletions, pubkey)
}

// assemble is the pure core: newest folder per d-tag, minus NIP-09 deletions.
func assemble(folderEvents, deletions []*nostr.Event, pubkey string) []Folder {
	// Latest deletion time per folder address (kind:pubkey:d).
	deletedAt := map[string]int64{}
	addrPrefix := fmt.Sprintf("%d:%s:%s", FolderKind, pubkey, FolderPrefix)
	for _, del := range deletions {
		for _, t := range del.Tags {
			if len(t) >= 2 && t[0] == "a" && strings.HasPrefix(t[1], addrPrefix) {
				if int64(del.CreatedAt) > deletedAt[t[1]] {
					deletedAt[t[1]] = int64(del.CreatedAt)
				}
			}
		}
	}

	// Newest event per d-tag.
	newest := map[string]*nostr.Event{}
	for _, ev := range folderEvents {
		id := firstTagValue(ev.Tags, "d")
		if id == "" || !strings.HasPrefix(id, FolderPrefix) {
			continue
		}
		if prev, ok := newest[id]; !ok || ev.CreatedAt > prev.CreatedAt {
			newest[id] = ev
		}
	}

	var out []Folder
	for _, ev := range newest {
		f := ParseFolder(ev)
		if f == nil {
			continue
		}
		addr := fmt.Sprintf("%d:%s:%s", FolderKind, pubkey, f.Identifier)
		if d, ok := deletedAt[addr]; ok && d >= int64(ev.CreatedAt) {
			continue // deleted after (or at) this version
		}
		out = append(out, *f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}
