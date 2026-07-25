package session_test

import (
	"context"
	"sync/atomic"
	"testing"

	"hanami/internal/session"
)

// A fresh session for a pubkey that already has a live session inherits that session's
// servers/relays, so a sign-in whose discovery is slow/failing still opens with the user's
// known locations instead of empty (which would show "1 copy / add a server").
func TestInstallSeedsFromSamePubkey(t *testing.T) {
	m := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	pk := "pkseed"
	m.Adopt(&session.Session{Pubkey: pk, Servers: []string{"https://s1", "https://s2"}, Relays: []string{"wss://r1"}})

	tok := m.Adopt(&session.Session{Pubkey: pk}) // empty; should inherit from the first
	s := m.Session(tok)
	if s == nil || len(s.Servers) != 2 || len(s.Relays) != 1 {
		t.Fatalf("new session should inherit servers/relays for the same pubkey, got servers=%v relays=%v", s.Servers, s.Relays)
	}
}

// A different pubkey does NOT inherit another user's locations.
func TestInstallDoesNotSeedAcrossPubkeys(t *testing.T) {
	m := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	m.Adopt(&session.Session{Pubkey: "pkA", Servers: []string{"https://s1"}, Relays: []string{"wss://r1"}})
	tok := m.Adopt(&session.Session{Pubkey: "pkB"})
	if s := m.Session(tok); len(s.Servers) != 0 {
		t.Fatalf("a different pubkey must not inherit servers, got %v", s.Servers)
	}
}

// Background discovery retries when the Blossom server list comes back empty (a transient
// relay miss), so the session ends up with the servers instead of empty.
func TestDiscoverRetriesUntilServers(t *testing.T) {
	var calls atomic.Int32
	m := session.NewManager(func(context.Context, string) ([]string, []string) {
		if calls.Add(1) < 2 {
			return nil, []string{"wss://r"} // first attempt: no servers (transient miss)
		}
		return []string{"https://s1"}, []string{"wss://r"} // retry: servers resolve
	})
	tok := m.ConnectNIP07(context.Background(), "pkretry")
	m.WaitDiscovery(tok)
	s := m.Session(tok)
	if s == nil || len(s.Servers) != 1 || s.Servers[0] != "https://s1" {
		t.Fatalf("discovery should retry until servers resolve, got %v (calls=%d)", s.Servers, calls.Load())
	}
	if calls.Load() < 2 {
		t.Fatalf("expected at least one retry, got %d calls", calls.Load())
	}
}
