// Package netguard provides SSRF-resistant HTTP clients. Each validates the
// concrete destination IP at dial time, after DNS resolution, and again on
// every redirect hop, since each hop re-dials, so a hostname (or a redirect)
// that resolves to a forbidden address is rejected on the wire. Two policies:
//
//   - NewClient (strict): blocks every non-public address. For fetching profile
//     avatars, which have no legitimate reason to live on an internal host.
//   - NewServerClient (relaxed): blocks only the never-legitimate targets,
//     link-local (incl. 169.254 cloud-metadata), multicast, and the unspecified
//     address, while allowing loopback and private/CGNAT ranges. hanami is
//     self-hosted and targets Tailscale (100.64.0.0/10) and LAN Blossom servers,
//     so those must stay reachable; the high-value pivot (cloud metadata) is what
//     we deny.
package netguard

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"syscall"
	"time"
)

// IsPublicIP reports whether an address is a routable public one, not loopback,
// private, unspecified, link-local (incl. 169.254 metadata), CGNAT, or multicast.
func IsPublicIP(ip net.IP) bool {
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return false
	}
	if v4 := ip.To4(); v4 != nil && v4[0] == 100 && v4[1]&0xc0 == 64 {
		return false // 100.64.0.0/10 carrier-grade NAT
	}
	return true
}

// isCloudMetadata reports whether ip is a known instance-metadata endpoint that
// sits INSIDE an otherwise-allowed range. Alibaba Cloud's 100.100.100.200 lives in
// the Tailscale CGNAT block (100.64.0.0/10), so the relaxed policy must deny it
// explicitly. AWS/GCP/Azure use 169.254.169.254, already denied as link-local.
func isCloudMetadata(ip net.IP) bool {
	return ip.Equal(net.IPv4(100, 100, 100, 200))
}

// isRoutableTarget reports whether an address is a plausible Blossom-server
// location: anything except link-local (169.254 cloud metadata), the Alibaba
// metadata IP, multicast, or the unspecified address. Loopback/private/CGNAT are
// allowed (self-hosted LAN, Tailscale, tests).
func isRoutableTarget(ip net.IP) bool {
	if ip == nil || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() ||
		isCloudMetadata(ip) {
		return false
	}
	return true
}

func control(allow func(net.IP) bool) func(string, string, syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip := net.ParseIP(host)
		if ip == nil || !allow(ip) {
			return fmt.Errorf("blocked non-routable address %s", address)
		}
		return nil
	}
}

func client(timeout time.Duration, allow func(net.IP) bool) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: (&net.Dialer{Timeout: 10 * time.Second, Control: control(allow)}).DialContext,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("stopped after 10 redirects")
			}
			return nil
		},
	}
}

// NewClient builds a strict SSRF-guarded client (public addresses only). timeout
// == 0 leaves per-request deadlines to the caller's context.
func NewClient(timeout time.Duration) *http.Client { return client(timeout, IsPublicIP) }

// NewServerClient builds a client for fetching user-configured Blossom servers.
// With allowPrivate true (the self-hosted default) it blocks
// link-local/metadata/multicast/unspecified but permits loopback and private/CGNAT
// ranges (LAN, Tailscale). With allowPrivate false it applies the strict
// public-only policy instead: a public multi-tenant instance must not let a
// member's server URL reach the host's own loopback/LAN (SSRF pivot), so those
// ranges are denied even though a single-user self-hoster would want them.
func NewServerClient(timeout time.Duration, allowPrivate bool) *http.Client {
	if allowPrivate {
		return client(timeout, isRoutableTarget)
	}
	return client(timeout, IsPublicIP)
}

// ScreenURL resolves rawurl's host and returns an error if any resolved address
// violates the same policy the guarded HTTP clients enforce (allowPrivate true =
// the relaxed self-hosted policy, false = public-only). It is a best-effort
// PRE-dial guard for libraries that do NOT expose a dial-time Control hook, e.g.
// go-nostr's websocket pool: unlike the guarded clients it cannot pin the checked
// IP to the one actually dialed, so a hostname that rebinds between this check and
// the dial can still slip through (a literal-IP target has no such window). Use it
// as defense-in-depth for websocket relay URLs, not as a sole control. It fails
// closed: an unparseable URL, a missing host, or an unresolvable name is rejected.
func ScreenURL(rawurl string, allowPrivate bool) error {
	u, err := url.Parse(rawurl)
	if err != nil {
		return fmt.Errorf("bad url: %w", err)
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("url has no host")
	}
	allow := IsPublicIP
	if allowPrivate {
		allow = isRoutableTarget
	}
	if ip := net.ParseIP(host); ip != nil {
		if !allow(ip) {
			return fmt.Errorf("blocked non-routable host %s", host)
		}
		return nil
	}
	ips, err := net.LookupIP(host)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", host, err)
	}
	if len(ips) == 0 {
		return fmt.Errorf("no addresses for %s", host)
	}
	for _, ip := range ips {
		if !allow(ip) {
			return fmt.Errorf("blocked non-routable host %s (resolves to %s)", host, ip)
		}
	}
	return nil
}
