package session_test

import (
	"context"
	"strings"
	"testing"

	"hanami/internal/session"
)

// A single pubkey's concurrent sessions are capped (CF2), so a member scripting
// repeated valid sign-ins can't grow the session map without bound. The cap is 16
// (maxSessionsPerPubkey); 40 sign-ins must not leave more than that.
func TestSessionsCappedPerPubkey(t *testing.T) {
	m := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	pk := strings.Repeat("a", 64)

	for i := 0; i < 40; i++ {
		if tok := m.ConnectNIP07(context.Background(), pk); tok == "" {
			t.Fatalf("sign-in %d returned no token", i)
		}
	}

	count := 0
	for _, s := range m.Sessions() {
		if s.Pubkey == pk {
			count++
		}
	}
	if count > 16 {
		t.Errorf("sessions for one pubkey = %d, want <= 16 (must be capped)", count)
	}
	if count == 0 {
		t.Error("expected at least one live session for the pubkey")
	}
}
