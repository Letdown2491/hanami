package blossom

import (
	"testing"

	"github.com/nbd-wtf/go-nostr"
)

// Token audience (BUD-11 `server` tag): a token must name one of the hosts this
// instance answers to. The peer shapes matter as much as the replay case: a
// backup node dialed at a .fips or LAN name receives tokens tagged with THAT
// name, not with its own service_url, so checking service_url alone would
// reject real peers (the 0.13.0 regression this pins).
func TestTokenServerMismatch(t *testing.T) {
	tok := func(server string) *nostr.Event {
		ev := &nostr.Event{Kind: 24242, Tags: nostr.Tags{{"t", "upload"}}}
		if server != "" {
			ev.Tags = append(ev.Tags, nostr.Tag{"server", server})
		}
		return ev
	}
	// The audience predicate a caller supplies. Production builds this from the
	// instance's OWN identity (config.IsOwnName + this machine's bound addresses),
	// never from the request Host; see dashboard.tokenAudienceMismatch.
	ours := func(hosts ...string) func(string) bool {
		set := map[string]bool{}
		for _, h := range hosts {
			set[h] = true
		}
		return func(h string) bool { return set[h] }
	}
	cases := []struct {
		name     string
		tag      string
		isOurs   func(string) bool
		mismatch bool
	}{
		{"no server tag is always accepted", "", ours("hanami.example"), false},
		{"bare hostname matches", "hanami.example", ours("hanami.example"), false},
		{"full URL tag is normalized (compliance suite form)", "http://127.0.0.1:8799", ours("127.0.0.1"), false},
		{"port in the tag is ignored (reverse proxy)", "hanami.example:8787", ours("hanami.example"), false},
		{"trailing dot is stripped", "hanami.example.", ours("hanami.example"), false},
		{"uppercase is folded", "HANAMI.Example", ours("hanami.example"), false},
		{"our own mesh name", "npubself.fips", ours("npubself.fips"), false},
		{"another server's name is a replay", "evil.example", ours("hanami.example"), true},
		{"another server's IP is a replay", "203.0.113.9", ours("192.168.1.20"), true},
		{"another node's .fips is a replay", "npubevil.fips", ours("npubself.fips"), true},
		{"userinfo cannot smuggle a host", "http://hanami.example@evil.example/", ours("hanami.example"), true},
		{"a subdomain suffix is not a match", "hanami.example.evil.example", ours("hanami.example"), true},
		{"an unparseable tag never matches an empty audience", "http://[", ours(""), true},
	}
	for _, c := range cases {
		if got := TokenServerMismatch(tok(c.tag), c.isOurs); got != c.mismatch {
			t.Errorf("%s: TokenServerMismatch(%q) = %v, want %v", c.name, c.tag, got, c.mismatch)
		}
	}
}

// A scheme-less server URL used to normalize to an EMPTY host, which collapsed
// every such server onto the cache key "<pubkey>|" in ListAuthHeader and could
// hand a token signed for one server to another.
func TestNormalizeHostSchemeless(t *testing.T) {
	for _, in := range []string{"blossom.example", "blossom.example:8787", "BLOSSOM.example."} {
		if got := normalizeHost(in); got != "blossom.example" {
			t.Errorf("normalizeHost(%q) = %q, want blossom.example", in, got)
		}
	}
}
