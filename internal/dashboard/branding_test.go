package dashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

// An operator icon_path override is served instead of the built-in, and an unreadable path
// falls back to the default rather than blanking the branding.
func TestIconOverrideAndFallback(t *testing.T) {
	dir := t.TempDir()
	custom := filepath.Join(dir, "logo.png")
	// A tiny valid PNG header so http.DetectContentType reports image/png.
	pngBytes := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 32)...)
	if err := os.WriteFile(custom, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	if got := resolveImageAsset(custom, defaultIcon); !bytes.Equal(got.bytes, pngBytes) {
		t.Error("a readable override path should be served, not the default")
	}
	if got := resolveImageAsset(filepath.Join(dir, "nope.png"), defaultIcon); !bytes.Equal(got.bytes, defaultIcon) {
		t.Error("an unreadable override path should fall back to the embedded default")
	}
}

// NIP-11 advertises this instance's OWN /icon and /banner off its service_url, so each
// deployment brands itself with no shared external image host.
func TestRelayInfoSelfHostedBranding(t *testing.T) {
	d := brandingDashboard(t) // memberConfig sets service_url = http://local
	rr := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Accept", "application/nostr+json")
	d.serveRelayInfo(rr, req)

	var info relayInfo
	if err := json.Unmarshal(rr.Body.Bytes(), &info); err != nil {
		t.Fatalf("decode NIP-11: %v", err)
	}
	if info.Icon != "http://local/icon" {
		t.Errorf("icon = %q, want http://local/icon", info.Icon)
	}
	if info.Banner != "http://local/banner" {
		t.Errorf("banner = %q, want http://local/banner", info.Banner)
	}
}
