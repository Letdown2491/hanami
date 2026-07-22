package netguard

import "testing"

// ScreenURL is the best-effort pre-dial guard for websocket relay URLs (go-nostr
// has no dial-time Control hook). These cases use literal IPs so no DNS is
// touched: the check runs entirely on the parsed address.
func TestScreenURL(t *testing.T) {
	cases := []struct {
		url          string
		allowPrivate bool
		wantOK       bool
	}{
		{"ws://127.0.0.1:6379", false, false},           // loopback blocked (public policy)
		{"ws://127.0.0.1:6379", true, true},             // loopback allowed (self-host policy)
		{"http://169.254.169.254/latest", false, false}, // AWS/GCP metadata blocked
		{"http://169.254.169.254/", true, false},        // metadata blocked even relaxed
		{"ws://100.100.100.200", true, false},           // Alibaba metadata blocked relaxed
		{"wss://8.8.8.8", false, true},                  // public IP allowed
		{"wss://[::1]:443", false, false},               // IPv6 loopback blocked
		{"ws://[::ffff:127.0.0.1]", false, false},       // IPv4-mapped loopback blocked
		{"ws://10.0.0.5", false, false},                 // RFC1918 blocked on public policy
		{"ws://10.0.0.5", true, true},                   // RFC1918 allowed on self-host
		{"", false, false},                              // no host: fail closed
		{"ws://", false, false},                         // empty host: fail closed
	}
	for _, c := range cases {
		err := ScreenURL(c.url, c.allowPrivate)
		if (err == nil) != c.wantOK {
			t.Errorf("ScreenURL(%q, allowPrivate=%v) err=%v, wantOK=%v", c.url, c.allowPrivate, err, c.wantOK)
		}
	}
}
