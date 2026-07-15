// Package servernames stores per-user display names for Blossom servers as a
// NIP-78 application-data event (kind 30078, d="hanami/server-names"). The server
// URLs are already public in the user's kind:10063 list, so the names ride along
// as plaintext ["server", url, name] tags (mirroring kind:10063) rather than
// encrypted content: any client can read them, and there's no per-render decrypt
// cost. Replaceable, so republishing after an edit cleanly supersedes the old map.
//
// It's the first slice of hanami's nostr-hosted app data; later prefs can take
// their own d-tag under the same kind.
package servernames

import (
	"sort"
	"strings"

	"github.com/nbd-wtf/go-nostr"
)

const (
	// Kind is NIP-78 arbitrary application data.
	Kind = 30078
	// Identifier is the d-tag scoping this event to hanami's server-name map.
	Identifier = "hanami/server-names"
	// maxName bounds a label so a hostile or fat-fingered value can't bloat the event.
	maxName = 60
)

// normURL trims whitespace and a trailing slash so names key on the same URL form
// the kind:10063 server list uses.
func normURL(u string) string { return strings.TrimRight(strings.TrimSpace(u), "/") }

func clip(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > maxName {
		s = strings.TrimSpace(s[:maxName])
	}
	return s
}

// Parse extracts the url->name map from a kind:30078 server-names event. nil-safe;
// an absent event yields an empty (non-nil) map.
func Parse(ev *nostr.Event) map[string]string {
	out := map[string]string{}
	if ev == nil {
		return out
	}
	for _, t := range ev.Tags {
		if len(t) >= 3 && t[0] == "server" {
			if url, name := normURL(t[1]), clip(t[2]); url != "" && name != "" {
				out[url] = name
			}
		}
	}
	return out
}

// Event builds the replaceable kind:30078 event from a url->name map. Entries with
// an empty (or whitespace-only) name are dropped, so clearing a name reverts that
// server to its hostname. Tags are sorted by URL for a stable, diffable event.
func Event(names map[string]string) nostr.Event {
	urls := make([]string, 0, len(names))
	for u := range names {
		if nu := normURL(u); nu != "" && clip(names[u]) != "" {
			urls = append(urls, nu)
		}
	}
	sort.Strings(urls)
	tags := nostr.Tags{{"d", Identifier}}
	for _, u := range urls {
		// names is keyed by the caller's URL form; re-derive the clipped name.
		tags = append(tags, nostr.Tag{"server", u, clip(names[rawKey(names, u)])})
	}
	return nostr.Event{Kind: Kind, Tags: tags}
}

// rawKey finds the original map key whose normalized form is u (callers may key by
// a non-normalized URL). Falls back to u itself.
func rawKey(names map[string]string, u string) string {
	if _, ok := names[u]; ok {
		return u
	}
	for k := range names {
		if normURL(k) == u {
			return k
		}
	}
	return u
}

// Set returns a copy of names with url set to name (empty name removes it). Keys
// are normalized so lookups by the kind:10063 URL form always hit.
func Set(names map[string]string, url, name string) map[string]string {
	out := make(map[string]string, len(names)+1)
	for k, v := range names {
		if nk := normURL(k); nk != "" {
			out[nk] = v
		}
	}
	url = normURL(url)
	if name = clip(name); url != "" {
		if name == "" {
			delete(out, url)
		} else {
			out[url] = name
		}
	}
	return out
}
