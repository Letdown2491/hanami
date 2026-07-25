// Package library assembles the unified, cross-server view of a user's blobs,
// the heart of hanami's "powerful generic client for any Blossom server". It
// lists every server the user declares, dedupes by content hash, and records
// which servers hold each blob (Blossom's whole point: content replicated
// across many hosts). The built-in store is folded in directly, in-process, no
// HTTP self-call, so a blob hanami hosts appears instantly and is marked local.
//
// Ports the dedupe/merge core of loadLibrary in src/server.ts.
package library

import (
	"context"
	"errors"
	"log"
	"sort"
	"sync"

	"hanami/internal/blobstore"
	"hanami/internal/blossom"
	"hanami/internal/browsersign"
	"hanami/internal/signer"
)

// Item is one deduped blob and where it lives.
type Item struct {
	SHA256   string
	Size     int64
	Type     string
	Uploaded int64
	Servers  []string // remote servers known to hold it
	Local    bool     // held by the built-in store
}

// ServerStat is one remote server's reachability and blob count, for the sidebar.
type ServerStat struct {
	URL   string
	OK    bool
	Count int
}

// Library is the assembled cross-server view.
type Library struct {
	Items      []Item
	Servers    []ServerStat // per remote server, in declared order
	TotalBlobs int
}

// Load queries every server for the pubkey's blobs (concurrently), merges them
// with the local store, and dedupes by sha256. local and s may be nil (nil s =
// anonymous listing, for servers that allow it).
// isHexSHA reports whether s is a 64-char lowercase-hex content address.
func isHexSHA(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func Load(ctx context.Context, local *blobstore.Store, servers []string, pubkey string, s signer.Signer) Library {
	bySha := map[string]*Item{}
	// ensure returns the item for a sha, creating it on first sight. It rejects
	// any sha that isn't a 64-char lowercase-hex content address, critical
	// because remote /list responses are attacker-controlled, and a traversal
	// sha ("../../…") would otherwise flow into StoreBlob during repair/scrub.
	ensure := func(sha string) *Item {
		if !isHexSHA(sha) {
			return nil
		}
		it := bySha[sha]
		if it == nil {
			it = &Item{SHA256: sha}
			bySha[sha] = it
		}
		return it
	}

	// Local store first, read in-process, no network.
	if local != nil {
		for _, b := range local.All() {
			it := ensure(b.SHA256)
			if it == nil {
				continue
			}
			it.Local = true
			if b.Size > 0 {
				it.Size = b.Size
			}
			if b.Type != "" {
				it.Type = b.Type
			}
			if b.Uploaded > it.Uploaded {
				it.Uploaded = b.Uploaded
			}
		}
	}

	// Remote servers, concurrently.
	type listing struct {
		server string
		blobs  []blossom.BlobDescriptor
		ok     bool
	}
	results := make([]listing, len(servers))
	var wg sync.WaitGroup
	for i, server := range servers {
		wg.Add(1)
		go func(i int, server string) {
			defer wg.Done()
			blobs, err := blossom.ListServer(ctx, server, pubkey, s)
			if err != nil && !errors.Is(err, browsersign.ErrNoBrowser) {
				// A no-browser signer is expected graceful degradation (an auth-requiring
				// server listed at a load boundary, before the NIP-07 poll loop is up): the
				// server just falls back to HEAD-based durability, so don't log it as a
				// failure. Genuine errors (HTTP/timeout/etc.) are still worth surfacing.
				log.Printf("hanami: /list %s failed: %v", server, err)
			}
			results[i] = listing{server: server, blobs: blobs, ok: err == nil}
		}(i, server)
	}
	wg.Wait()

	stats := make([]ServerStat, 0, len(results))
	for _, r := range results {
		stats = append(stats, ServerStat{URL: r.server, OK: r.ok, Count: len(r.blobs)})
		if !r.ok {
			continue
		}
		for _, b := range r.blobs {
			it := ensure(b.SHA256)
			if it == nil {
				continue // skip a malformed/hostile sha from a remote /list
			}
			it.Servers = append(it.Servers, r.server)
			if it.Size == 0 && b.Size > 0 {
				it.Size = b.Size
			}
			if it.Type == "" && b.Type != "" {
				it.Type = b.Type
			}
			if b.Uploaded > it.Uploaded {
				it.Uploaded = b.Uploaded
			}
		}
	}

	items := make([]Item, 0, len(bySha))
	for _, it := range bySha {
		items = append(items, *it)
	}
	// Newest first; stable tiebreak on sha for determinism.
	sort.Slice(items, func(i, j int) bool {
		if items[i].Uploaded != items[j].Uploaded {
			return items[i].Uploaded > items[j].Uploaded
		}
		return items[i].SHA256 < items[j].SHA256
	})

	return Library{Items: items, Servers: stats, TotalBlobs: len(items)}
}
