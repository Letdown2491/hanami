package dashboard

import (
	"context"
	"testing"

	"hanami/internal/discovery"
	"hanami/internal/session"
)

func profOf(d *Dashboard, pk string) discovery.Profile {
	d.profileMu.Lock()
	defer d.profileMu.Unlock()
	return d.profiles[pk].prof
}

// A transient empty kind:0 fetch must not blank a profile we already resolved: the header
// avatar/name keep their last-good value instead of dropping to the generic identicon.
func TestStoreProfileKeepsLastGoodOnEmpty(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	pk := "pkprof"

	d.storeProfile(pk, discovery.Profile{Name: "Alice", Picture: "https://x/a.png"})
	d.storeProfile(pk, discovery.Profile{}) // a relay miss

	if got := profOf(d, pk); got.Name != "Alice" || got.Picture != "https://x/a.png" {
		t.Fatalf("an empty fetch blanked a good profile: %+v", got)
	}
}

// A resolved profile is persisted and reloaded, so the avatar/name survive a restart even if
// discovery is down at startup.
func TestProfilesPersistAndLoad(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)

	d.storeProfile("pk1", discovery.Profile{Name: "Bob", Picture: "https://x/b.png"}) // writes profiles.json

	// Simulate a restart: drop the in-memory cache, then load from disk.
	d.profileMu.Lock()
	d.profiles = map[string]profEntry{}
	d.profileMu.Unlock()
	d.loadProfiles()

	if got := profOf(d, "pk1"); got.Name != "Bob" || got.Picture != "https://x/b.png" {
		t.Fatalf("profile did not persist/reload: %+v", got)
	}
}
