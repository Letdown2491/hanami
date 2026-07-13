package privatelist

import (
	"context"
	"strconv"
	"strings"

	"github.com/nbd-wtf/go-nostr"
)

// PublicFileKind is the addressable per-file "public file reference" event — the
// plaintext twin of FileKind (kind:30064) defined in docs/private-files.md. It
// carries a file's NIP-94 metadata (name, type, size, dim, alt, placement) in
// plaintext tags, keyed by the blob hash (`d = x`), so any file can be renamed
// independently of whether it belongs to a folder. PROVISIONAL: pending a
// reserved kind number.
const PublicFileKind = 30065

// FileMeta is the decoded metadata from a public reference event. It is the
// public counterpart to PrivateEntry: no key material, plaintext tags.
type FileMeta struct {
	SHA256  string
	Name    string
	Type    string
	Size    *int64
	Dim     string
	Alt     string
	Servers []string
}

// FetchPublicFiles returns the pubkey's current public-file reference events,
// decoded — the newest event per d-tag with NIP-09 deletions applied. Unlike the
// private twin these need no decrypt (plaintext tags), so they are decoded
// inline without an event-ID cache.
func FetchPublicFiles(ctx context.Context, pool *nostr.SimplePool, relays []string, pubkey string) []FileMeta {
	if pool == nil || len(relays) == 0 {
		return nil
	}
	var files, deletions []*nostr.Event
	for ie := range pool.FetchMany(ctx, relays, nostr.Filter{
		Kinds:   []int{PublicFileKind, 5},
		Authors: []string{pubkey},
	}) {
		if ie.Event.Kind == 5 {
			deletions = append(deletions, ie.Event)
		} else {
			files = append(files, ie.Event)
		}
	}
	events := assembleFiles(files, deletions, pubkey, PublicFileKind)
	out := make([]FileMeta, 0, len(events))
	for _, ev := range events {
		if m := DecodePublicFileEvent(ev); m != nil {
			out = append(out, *m)
		}
	}
	return out
}

// DecodePublicFileEvent reads a kind:30065 event's plaintext tags into a
// FileMeta. Returns nil if it lacks a blob address (d/x).
func DecodePublicFileEvent(ev *nostr.Event) *FileMeta {
	m := &FileMeta{}
	for _, t := range ev.Tags {
		if len(t) < 2 {
			continue
		}
		switch t[0] {
		case "x", "d":
			if m.SHA256 == "" {
				m.SHA256 = strings.ToLower(t[1])
			}
		case "name":
			m.Name = t[1]
		case "m":
			m.Type = t[1]
		case "size":
			if n, err := strconv.ParseInt(t[1], 10, 64); err == nil {
				m.Size = &n
			}
		case "dim":
			m.Dim = t[1]
		case "alt":
			m.Alt = t[1]
		case "server":
			if t[1] != "" {
				m.Servers = append(m.Servers, t[1])
			}
		}
	}
	if m.SHA256 == "" {
		return nil
	}
	return m
}

// PublicFileTags builds the plaintext tag set for a kind:30065 event, in the
// canonical order from docs/private-files.md. `d` and `x` are the blob hash;
// `alt` defaults to `name`; `dim` is emitted only for images that carry it.
func PublicFileTags(m FileMeta) nostr.Tags {
	sha := strings.ToLower(m.SHA256)
	tags := nostr.Tags{
		nostr.Tag{"d", sha},
		nostr.Tag{"x", sha},
	}
	if m.Name != "" {
		tags = append(tags, nostr.Tag{"name", m.Name})
	}
	if m.Type != "" {
		tags = append(tags, nostr.Tag{"m", m.Type})
	}
	if m.Size != nil {
		tags = append(tags, nostr.Tag{"size", strconv.FormatInt(*m.Size, 10)})
	}
	if m.Dim != "" {
		tags = append(tags, nostr.Tag{"dim", m.Dim})
	}
	alt := m.Alt
	if alt == "" {
		alt = m.Name
	}
	if alt != "" {
		tags = append(tags, nostr.Tag{"alt", alt})
	}
	for _, s := range m.Servers {
		if s != "" {
			tags = append(tags, nostr.Tag{"server", s})
		}
	}
	return tags
}
