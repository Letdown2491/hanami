package netguard

import (
	"net"
	"testing"
)

// The SSRF guard must reject internal targets (loopback, private, cloud
// metadata, CGNAT, unspecified, multicast) and allow ordinary public addresses.
func TestIsPublicIP(t *testing.T) {
	cases := []struct {
		ip   string
		want bool
	}{
		{"1.1.1.1", true},
		{"140.82.113.3", true}, // github
		{"2606:4700:4700::1111", true},
		{"127.0.0.1", false},
		{"::1", false},
		{"::ffff:127.0.0.1", false}, // IPv4-mapped loopback
		{"10.0.0.5", false},
		{"172.16.9.9", false},
		{"192.168.1.10", false},
		{"169.254.169.254", false}, // cloud metadata
		{"fd00::1", false},         // ULA
		{"fe80::1", false},         // link-local
		{"100.64.0.1", false},      // CGNAT
		{"0.0.0.0", false},
		{"224.0.0.1", false}, // multicast
	}
	for _, c := range cases {
		ip := net.ParseIP(c.ip)
		if ip == nil {
			t.Fatalf("bad test IP %q", c.ip)
		}
		if got := IsPublicIP(ip); got != c.want {
			t.Errorf("IsPublicIP(%s) = %v, want %v", c.ip, got, c.want)
		}
	}

	// The strict Control (avatars) blocks host:port internal targets.
	strict := control(IsPublicIP)
	if err := strict("tcp", "169.254.169.254:80", nil); err == nil {
		t.Error("strict guard should block cloud metadata")
	}
	if err := strict("tcp", "127.0.0.1:80", nil); err == nil {
		t.Error("strict guard should block loopback")
	}
	if err := strict("tcp", "1.1.1.1:443", nil); err != nil {
		t.Errorf("strict guard should allow a public address: %v", err)
	}
}

// The relaxed server policy still blocks cloud metadata but allows loopback and
// LAN/Tailscale (self-hosted Blossom servers).
func TestServerPolicy(t *testing.T) {
	block := []string{"169.254.169.254", "fe80::1", "224.0.0.1", "0.0.0.0"}
	allow := []string{"1.1.1.1", "127.0.0.1", "192.168.1.10", "10.0.0.5", "100.64.0.1"}
	for _, s := range block {
		if isRoutableTarget(net.ParseIP(s)) {
			t.Errorf("server policy should block %s", s)
		}
	}
	for _, s := range allow {
		if !isRoutableTarget(net.ParseIP(s)) {
			t.Errorf("server policy should allow %s", s)
		}
	}
}
