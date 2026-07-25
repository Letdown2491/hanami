// Package discovery resolves a user's Nostr-declared infrastructure: their
// NIP-65 relay list (kind 10002) and their Blossom server list (kind 10063 /
// BUD-03), plus their kind-0 profile. Ports resolveServers + fetchProfile from
// the TypeScript daemon. These are networked (they hit relays over websockets),
// so they are exercised against live relays rather than in the offline suite.
package discovery

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/nbd-wtf/go-nostr"
)

const (
	kindRelayList     = 10002 // NIP-65
	kindBlossomServer = 10063 // BUD-03 / NIP-B7
	kindProfile       = 0

	// lookupTimeout bounds each relay lookup so an unreachable relay degrades to
	// an empty result instead of hanging the sign-in (matches the TS withTimeout).
	lookupTimeout = 6 * time.Second
)

// BootstrapRelays are used only to discover the user's own NIP-65 relay list;
// once found, all further reads go to the user's chosen relays. The default is a
// small well-known set; an operator overrides it (config bootstrap_relays) with
// relays their host can actually reach that hold their relay list, so discovery
// isn't hostage to a hardcoded relay dying or being unreachable from the host.
var BootstrapRelays = []string{
	"wss://relay.primal.net",
	"wss://purplepag.es",
	"wss://nos.lol",
}

// SetBootstrapRelays overrides the default bootstrap relay set with the operator's
// configured list (deduped). An empty list keeps the built-in default. Set once at
// startup, before any discovery runs.
func SetBootstrapRelays(relays []string) {
	if len(relays) > 0 {
		BootstrapRelays = dedupe(relays)
	}
}

// relayScreen, when set, filters user-declared (kind:10002) relay URLs before the
// pool dials them. go-nostr's websocket pool has no dial-time SSRF guard (unlike
// the guarded HTTP clients), so on a PUBLIC instance a member could list an
// internal ws:// URL in their relay list and drive the daemon into probing the
// host's own loopback/LAN. A public operator sets this (via SetRelayScreen) to a
// netguard-backed public-only check; a self-hoster leaves it nil (local relays
// are legitimate and no per-lookup DNS cost is paid). Bootstrap relays are
// hardcoded and public, so they are never screened.
var relayScreen func(url string) bool

// SetRelayScreen installs a predicate that reports whether a user-declared relay
// URL may be dialed. nil (the default) allows all. Set once at startup.
func SetRelayScreen(ok func(url string) bool) { relayScreen = ok }

// screenRelays drops any declared relay the screen rejects. A no-op when no
// screen is installed (self-hosted default), so it adds no cost there.
func screenRelays(relays []string) []string {
	if relayScreen == nil {
		return relays
	}
	out := relays[:0]
	for _, r := range relays {
		if relayScreen(r) {
			out = append(out, r)
		}
	}
	return out
}

// Resolved is a user's discovered relays and Blossom servers.
type Resolved struct {
	Relays  []string
	Servers []string
}

func single(ctx context.Context, pool *nostr.SimplePool, relays []string, kind int, pubkey string) *nostr.Event {
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	// First-to-answer (QuerySingle), NOT newest-wins-across-all-relays: QuerySingle
	// returns the moment any relay yields the event and cancels the rest, so one
	// unreachable relay can't stall the lookup. FetchManyReplaceable instead waits
	// for every relay to finish (go-nostr's EnsureRelay ignores this ctx during
	// connect), so a single dead bootstrap relay (e.g. an IPv6-only host on a
	// v4-only network) burns the whole timeout budget and starves the next lookup,
	// which then returns nothing. Discovery events change rarely, so first-to-answer
	// is the right trade here; the private-list rewrite keeps newest-wins where a
	// stale version would actually lose data.
	ev := pool.QuerySingle(ctx, relays, nostr.Filter{Kinds: []int{kind}, Authors: []string{pubkey}})
	if ev == nil {
		return nil
	}
	return ev.Event
}

// ResolveServers discovers the user's relays (NIP-65) then their Blossom servers
// (kind 10063). Falls back to the bootstrap relays when no relay list is found.
func ResolveServers(ctx context.Context, pool *nostr.SimplePool, pubkey string) Resolved {
	relays := BootstrapRelays
	if ev := single(ctx, pool, BootstrapRelays, kindRelayList, pubkey); ev != nil {
		var declared []string
		for _, t := range ev.Tags {
			if len(t) >= 2 && t[0] == "r" && t[1] != "" {
				declared = append(declared, t[1])
			}
		}
		if declared = screenRelays(dedupe(declared)); len(declared) > 0 {
			relays = declared
		}
	}

	var servers []string
	if ev := single(ctx, pool, relays, kindBlossomServer, pubkey); ev != nil {
		for _, t := range ev.Tags {
			if len(t) >= 2 && t[0] == "server" && t[1] != "" {
				servers = append(servers, strings.TrimRight(t[1], "/"))
			}
		}
	}
	return Resolved{Relays: relays, Servers: dedupe(servers)}
}

// dedupe returns items with duplicates removed, preserving first-seen order (a
// relay/server list can name the same URL twice, which would double the fan-out).
func dedupe(items []string) []string {
	seen := make(map[string]bool, len(items))
	out := items[:0]
	for _, it := range items {
		if !seen[it] {
			seen[it] = true
			out = append(out, it)
		}
	}
	return out
}

// Profile is the user's kind-0 metadata for the header.
type Profile struct {
	Name    string
	Picture string
	NIP05   string
}

// ResolveProfile discovers a pubkey's own NIP-65 relays (falling back to the
// bootstrap set) and reads their kind:0 metadata from there, so someone else's
// profile never depends on a hardcoded indexer. We prefer their write relays
// (where they publish), a bare "r" tag counts as both read and write.
func ResolveProfile(ctx context.Context, pool *nostr.SimplePool, pubkey string) Profile {
	relays := BootstrapRelays
	if ev := single(ctx, pool, BootstrapRelays, kindRelayList, pubkey); ev != nil {
		var declared []string
		for _, t := range ev.Tags {
			if len(t) >= 2 && t[0] == "r" && t[1] != "" && (len(t) < 3 || t[2] == "write") {
				declared = append(declared, t[1])
			}
		}
		if declared = screenRelays(dedupe(declared)); len(declared) > 0 {
			relays = declared
		}
	}
	return FetchProfile(ctx, pool, relays, pubkey)
}

// FetchProfile reads the user's kind-0 metadata.
func FetchProfile(ctx context.Context, pool *nostr.SimplePool, relays []string, pubkey string) Profile {
	ev := single(ctx, pool, relays, kindProfile, pubkey)
	if ev == nil {
		return Profile{}
	}
	var meta struct {
		Name        string `json:"name"`
		DisplayName string `json:"display_name"`
		Picture     string `json:"picture"`
		NIP05       string `json:"nip05"`
	}
	if json.Unmarshal([]byte(ev.Content), &meta) != nil {
		return Profile{}
	}
	name := strings.TrimSpace(meta.DisplayName)
	if name == "" {
		name = strings.TrimSpace(meta.Name)
	}
	return Profile{Name: name, Picture: strings.TrimSpace(meta.Picture), NIP05: strings.TrimSpace(meta.NIP05)}
}
