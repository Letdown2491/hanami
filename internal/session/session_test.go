package session_test

import (
	"context"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/session"
)

// A discovery that comes back empty (a transient relay failure) must not blank a server
// list that was already discovered: it is kept as the last-good copy, so a relay hiccup
// (notably on a restart) can't wipe the operator's servers.
func TestEmptyDiscoveryKeepsLastGoodServers(t *testing.T) {
	servers := []string{"https://s1", "https://s2"}
	relays := []string{"wss://r1"}
	m := session.NewManager(func(ctx context.Context, pubkey string) ([]string, []string) {
		return servers, relays
	})
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	tok := m.ConnectNIP07(context.Background(), pk)
	m.WaitDiscovery(tok)
	if s := m.Session(tok); len(s.Servers) != 2 {
		t.Fatalf("initial discovery: servers = %v, want 2", s.Servers)
	}
	// The next discovery fails and returns empty; the good list must survive.
	servers, relays = nil, nil
	m.Resync(tok, time.Second)
	if s := m.Session(tok); len(s.Servers) != 2 {
		t.Fatalf("empty discovery blanked the server list: got %v, want the last-good 2", s.Servers)
	}
}

func TestConnectAndDisconnect(t *testing.T) {
	stubServers := []string{"https://blossom.example.com"}
	m := session.NewManager(func(ctx context.Context, pubkey string) ([]string, []string) {
		return stubServers, []string{"wss://relay.example.com"}
	})

	if len(m.Sessions()) != 0 {
		t.Fatal("expected no session initially")
	}

	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())

	// A NIP-07 session with no browser-signer factory (as in these tests) is
	// signer-less: identity present, no upload capability.
	tok := m.ConnectNIP07(context.Background(), pk)
	// Identity is available immediately; servers resolve in the background.
	s := m.Session(tok)
	if s == nil {
		t.Fatal("expected a session after connect")
	}
	if s.Pubkey != pk {
		t.Errorf("pubkey = %s, want %s", s.Pubkey, pk)
	}
	if s.CanUpload() {
		t.Error("signer-less session should not be able to upload")
	}
	m.WaitDiscovery(tok)
	s = m.Session(tok)
	if len(s.Servers) != 1 || s.Servers[0] != stubServers[0] {
		t.Errorf("servers = %v, want %v", s.Servers, stubServers)
	}

	m.Disconnect(tok)
	if len(m.Sessions()) != 0 {
		t.Error("expected no session after disconnect")
	}
}

// Two concurrent sessions with different pubkeys resolve independently by token.
func TestConcurrentSessionsAreIsolated(t *testing.T) {
	m := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	pkA, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	pkB, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())

	tokA := m.ConnectNIP07(context.Background(), pkA)
	tokB := m.ConnectNIP07(context.Background(), pkB)

	if tokA == tokB {
		t.Fatal("distinct sign-ins must get distinct tokens")
	}
	if s := m.Session(tokA); s == nil || s.Pubkey != pkA {
		t.Errorf("tokA resolves to %+v, want pubkey %s", s, pkA)
	}
	if s := m.Session(tokB); s == nil || s.Pubkey != pkB {
		t.Errorf("tokB resolves to %+v, want pubkey %s", s, pkB)
	}
	if len(m.Sessions()) != 2 {
		t.Fatalf("Sessions() = %d, want 2", len(m.Sessions()))
	}
	// Logging one out leaves the other untouched.
	m.Disconnect(tokA)
	if m.Session(tokA) != nil {
		t.Error("tokA should be gone after disconnect")
	}
	if s := m.Session(tokB); s == nil || s.Pubkey != pkB {
		t.Error("tokB should survive tokA's logout")
	}
}

// Connect must return immediately even if discovery is slow (unreachable
// relays); the session identity is usable at once, servers fill in later.
func TestConnectDoesNotBlockOnSlowDiscovery(t *testing.T) {
	release := make(chan struct{})
	m := session.NewManager(func(ctx context.Context, pubkey string) ([]string, []string) {
		<-release // simulate a slow/hanging relay lookup
		return []string{"https://late.example"}, nil
	})
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())

	tok := m.ConnectNIP07(context.Background(), pk)
	// Returned without waiting on discovery: identity present, servers not yet.
	s := m.Session(tok)
	if s == nil || s.Pubkey != pk {
		t.Fatalf("session not usable immediately: %+v", s)
	}
	if len(s.Servers) != 0 {
		t.Errorf("servers = %v, want empty until discovery completes", s.Servers)
	}

	close(release) // let discovery finish
	m.WaitDiscovery(tok)
	if s := m.Session(tok); len(s.Servers) != 1 {
		t.Errorf("servers after discovery = %v, want 1", s.Servers)
	}
}
