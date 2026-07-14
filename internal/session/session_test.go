package session_test

import (
	"context"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/session"
)

func TestReadOnlyConnectAndDisconnect(t *testing.T) {
	stubServers := []string{"https://blossom.example.com"}
	m := session.NewManager(func(ctx context.Context, pubkey string) ([]string, []string) {
		return stubServers, []string{"wss://relay.example.com"}
	})

	if len(m.Sessions()) != 0 {
		t.Fatal("expected no session initially")
	}

	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)

	tok, err := m.ConnectReadOnly(context.Background(), npub)
	if err != nil {
		t.Fatalf("ConnectReadOnly: %v", err)
	}
	// Identity is available immediately; servers resolve in the background.
	s := m.Session(tok)
	if s == nil {
		t.Fatal("expected a session after connect")
	}
	if s.Pubkey != pk {
		t.Errorf("pubkey = %s, want %s", s.Pubkey, pk)
	}
	if s.CanUpload() {
		t.Error("read-only session should not be able to upload")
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
	npubA, _ := nip19.EncodePublicKey(pkA)
	npubB, _ := nip19.EncodePublicKey(pkB)

	tokA, _ := m.ConnectReadOnly(context.Background(), npubA)
	tokB, _ := m.ConnectReadOnly(context.Background(), npubB)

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
	npub, _ := nip19.EncodePublicKey(pk)

	tok, err := m.ConnectReadOnly(context.Background(), npub)
	if err != nil {
		t.Fatal(err)
	}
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

func TestConnectReadOnlyRejectsBadInput(t *testing.T) {
	m := session.NewManager(func(ctx context.Context, pubkey string) ([]string, []string) {
		return nil, nil
	})
	if _, err := m.ConnectReadOnly(context.Background(), "not-an-npub"); err == nil {
		t.Error("expected an error for invalid npub")
	}
	if len(m.Sessions()) != 0 {
		t.Error("failed connect must not set a session")
	}
}
