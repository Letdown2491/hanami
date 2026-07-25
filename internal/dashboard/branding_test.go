package dashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/blobstore"
	"hanami/internal/session"
)

func brandingDashboard(t *testing.T) *Dashboard {
	t.Helper()
	dir := t.TempDir()
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)
	cfg := memberConfig(t, dir, npub)
	store, _ := blobstore.Open(dir)
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	return New(cfg, store, sessions, nil)
}

// The icon/banner serve the embedded default bytes from our own origin (no network), with an
// image content-type, so the sign-in card renders them under the strict img-src 'self' CSP.
func TestIconBannerServeEmbedded(t *testing.T) {
	d := brandingDashboard(t)
	for _, tc := range []struct {
		path string
		h    http.HandlerFunc
		want []byte
	}{
		{"/icon", d.Icon, defaultIcon},
		{"/banner", d.Banner, defaultBanner},
	} {
		rr := httptest.NewRecorder()
		tc.h(rr, httptest.NewRequest("GET", tc.path, nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: status %d, want 200", tc.path, rr.Code)
		}
		if ct := rr.Header().Get("Content-Type"); len(ct) < 6 || ct[:6] != "image/" {
			t.Errorf("%s: content-type %q, want image/*", tc.path, ct)
		}
		if !bytes.Equal(rr.Body.Bytes(), tc.want) {
			t.Errorf("%s: body did not match the embedded default", tc.path)
		}
	}
}


func relayInfoOf(t *testing.T, d *Dashboard) relayInfo {
	t.Helper()
	rr := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Accept", "application/nostr+json")
	d.serveRelayInfo(rr, req)
	var info relayInfo
	if err := json.Unmarshal(rr.Body.Bytes(), &info); err != nil {
		t.Fatalf("decode NIP-11: %v", err)
	}
	return info
}

// NIP-11 advertises CDN image URLs by DEFAULT, not the instance's own server, so relay-
// directory crawlers don't put load on the operator. (It must NOT derive from service_url.)
func TestRelayInfoBrandingDefaultsToCDN(t *testing.T) {
	info := relayInfoOf(t, brandingDashboard(t)) // memberConfig sets service_url = http://local
	if info.Icon != defaultNip11Icon {
		t.Errorf("icon = %q, want the CDN default %q", info.Icon, defaultNip11Icon)
	}
	if info.Banner != defaultNip11Banner {
		t.Errorf("banner = %q, want the CDN default %q", info.Banner, defaultNip11Banner)
	}
	if strings.Contains(info.Icon, "local") || strings.Contains(info.Banner, "local") {
		t.Error("NIP-11 branding must not derive from service_url (that would point crawlers at the operator)")
	}
}

// nip11_icon_url / nip11_banner_url override the CDN defaults (e.g. an operator's own CDN, or
// their /icon if they accept the crawler traffic).
func TestRelayInfoBrandingOverride(t *testing.T) {
	d := brandingDashboard(t)
	d.cfg.Nip11IconURL = "https://my.cdn/i.png"
	d.cfg.Nip11BannerURL = "https://my.cdn/b.jpg"
	info := relayInfoOf(t, d)
	if info.Icon != "https://my.cdn/i.png" || info.Banner != "https://my.cdn/b.jpg" {
		t.Errorf("override not applied: icon=%q banner=%q", info.Icon, info.Banner)
	}
}
