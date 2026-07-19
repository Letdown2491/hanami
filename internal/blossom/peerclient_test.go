package blossom

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A configured peer may live on a ULA / `.fips` (fd00::/8) address, so the peer
// client must NOT apply the strict SSRF policy even when the instance is hardened
// (restrict_servers_to_public → SetServerPolicy(false)). Without the exemption a
// public instance can't back up to a FIPS peer.
func TestPeerClientBypassesSSRFForULA(t *testing.T) {
	SetServerPolicy(false) // strict: guardedClient blocks private/ULA
	defer SetServerPolicy(true)

	const ula = "http://[fd00::1]:8787/x" // FIPS-mesh-style ULA, nothing listening
	do := func(c *http.Client) error {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ula, nil)
		_, err := c.Do(req)
		return err
	}

	// The strict guarded client blocks it at the SSRF layer.
	if err := do(guardedClient); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Errorf("strict guardedClient should SSRF-block a ULA target, got: %v", err)
	}
	// The peer client gets past the guard: it fails to connect (nothing there),
	// but the failure must not be an SSRF block.
	if err := do(PeerClient()); err == nil {
		t.Error("peer client should fail to connect (no server), got nil")
	} else if strings.Contains(err.Error(), "blocked") {
		t.Errorf("peer client must NOT SSRF-block a ULA peer, got: %v", err)
	}
}
