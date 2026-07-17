package dashboard

import (
	"testing"

	"hanami/internal/config"
)

func TestRemoteServersDropsOwnServiceURL(t *testing.T) {
	d := &Dashboard{cfg: &config.Config{ServiceURL: "https://blossom.geektoshi.tech"}}

	in := []string{
		"https://blossom.geektoshi.tech",  // exact
		"https://blossom.geektoshi.tech/", // trailing slash
		"blossom.geektoshi.tech",          // no scheme
		"https://blossom.nostr.build",     // a real remote — kept
		"https://cdn.satellite.earth",     // a real remote — kept
	}
	got := d.remoteServers(in)

	want := []string{"https://blossom.nostr.build", "https://cdn.satellite.earth"}
	if len(got) != len(want) {
		t.Fatalf("remoteServers = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("remoteServers[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestRemoteServersNoServiceURL(t *testing.T) {
	// With no service_url configured, nothing is dropped.
	d := &Dashboard{cfg: &config.Config{ServiceURL: ""}}
	in := []string{"https://a.example", "https://b.example"}
	if got := d.remoteServers(in); len(got) != 2 {
		t.Errorf("remoteServers with empty service_url = %v, want unchanged", got)
	}
}
