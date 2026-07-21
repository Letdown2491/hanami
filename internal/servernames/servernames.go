// Package servernames provides the normalization and set helper for per-user Blossom
// server display names. The names are stored ENCRYPTED via hanami's NIP-78 app-data
// layer (kind:30078, d="hanami/server-names", NIP-44-to-self) — this package no longer
// builds or parses the on-wire event (that lived in the abandoned plaintext design);
// it only keeps the url->name map tidy. See internal/dashboard/appdata_servernames.go.
package servernames

import "strings"

// maxName bounds a label so a hostile or fat-fingered value can't bloat the record.
const maxName = 60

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
