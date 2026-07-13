package session_test

import (
	"context"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/session"
)

func TestReadOnlyConnectAndDisconnect(t *testing.T) {
	// Stub discoverer — no network.
	stubServers := []string{"https://blossom.example.com"}
	m := session.NewManager(func(ctx context.Context, pubkey string) ([]string, []string) {
		return stubServers, []string{"wss://relay.example.com"}
	})

	if m.Current() != nil {
		t.Fatal("expected no session initially")
	}

	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)

	if err := m.ConnectReadOnly(context.Background(), npub); err != nil {
		t.Fatalf("ConnectReadOnly: %v", err)
	}
	// Identity is available immediately; servers resolve in the background.
	s := m.Current()
	if s == nil {
		t.Fatal("expected a session after connect")
	}
	if s.Pubkey != pk {
		t.Errorf("pubkey = %s, want %s", s.Pubkey, pk)
	}
	if s.CanUpload() {
		t.Error("read-only session should not be able to upload")
	}
	m.WaitDiscovery()
	s = m.Current()
	if len(s.Servers) != 1 || s.Servers[0] != stubServers[0] {
		t.Errorf("servers = %v, want %v", s.Servers, stubServers)
	}

	m.Disconnect()
	if m.Current() != nil {
		t.Error("expected no session after disconnect")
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

	if err := m.ConnectReadOnly(context.Background(), npub); err != nil {
		t.Fatal(err)
	}
	// Returned without waiting on discovery: identity present, servers not yet.
	s := m.Current()
	if s == nil || s.Pubkey != pk {
		t.Fatalf("session not usable immediately: %+v", s)
	}
	if len(s.Servers) != 0 {
		t.Errorf("servers = %v, want empty until discovery completes", s.Servers)
	}

	close(release) // let discovery finish
	m.WaitDiscovery()
	if s := m.Current(); len(s.Servers) != 1 {
		t.Errorf("servers after discovery = %v, want 1", s.Servers)
	}
}

func TestConnectReadOnlyRejectsBadInput(t *testing.T) {
	m := session.NewManager(func(ctx context.Context, pubkey string) ([]string, []string) {
		return nil, nil
	})
	if err := m.ConnectReadOnly(context.Background(), "not-an-npub"); err == nil {
		t.Error("expected an error for invalid npub")
	}
	if m.Current() != nil {
		t.Error("failed connect must not set a session")
	}
}
