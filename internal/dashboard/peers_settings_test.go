package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/blobstore"
	"hanami/internal/config"
	"hanami/internal/session"
	"hanami/internal/signer"
)

// ownerDash builds a Dashboard from a real config.Load (so the owner + peer
// stores exist), seeded with one config-pinned peer, and returns the owner's
// pubkey. Mirrors production wiring, which the literal-Config testDash can't
// reach (peerStore + members are Load-only).
func ownerDash(t *testing.T) (*Dashboard, *session.Manager, string) {
	t.Helper()
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	dir := t.TempDir()
	sk := nostr.GeneratePrivateKey()
	pk, _ := nostr.GetPublicKey(sk)
	npub, _ := nip19.EncodePublicKey(pk)

	toml := "data_dir = \"" + dir + "\"\n" +
		"service_url = \"http://localhost:8787\"\n" +
		"owner_npub = \"" + npub + "\"\n" +
		"allowed_hosts = [\"example.com\"]\n\n" +
		"[[peers]]\n" +
		"url = \"https://home.example\"\n" +
		"name = \"home box\"\n"
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	store, err := blobstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return New(cfg, store, sessions, nil), sessions, pk
}

// ownerDashWithPeer builds a Dashboard (real config.Load, so the node key exists)
// seeded with one outbound peer at peerURL, and returns it plus the instance's
// node signer (what the replication driver signs with).
func ownerDashWithPeer(t *testing.T, peerURL string) (*Dashboard, signer.Signer) {
	t.Helper()
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	dir := t.TempDir()
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)
	toml := "data_dir = \"" + dir + "\"\n" +
		"service_url = \"http://localhost:8790\"\n" +
		"owner_npub = \"" + npub + "\"\n" +
		"allowed_hosts = [\"example.com\"]\n\n" +
		"[[peers]]\nurl = \"" + peerURL + "\"\nname = \"target\"\n"
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	store, err := blobstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return New(cfg, store, sessions, nil), cfg.InstanceSigner()
}

func getSettings(d *Dashboard, tok, pane string) string {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/settings?p="+pane, nil)
	req.Header.Set("Accept", "text/html")
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
	d.ServeSettings(rec, req)
	return rec.Body.String()
}

// The owner sees the Peers pane: the config-pinned peer renders with its name
// and a "config" tag (not removable), and its backup-only state shows. A
// UI-added peer round-trips through EditPeers and then renders with a Remove
// control, proving add + persistence + render end to end.
func TestPeersPaneOwner(t *testing.T) {
	d, sessions, pk := ownerDash(t)
	tok := sessions.Adopt(&session.Session{Pubkey: pk})

	body := getSettings(d, tok, "peers")
	for _, want := range []string{"Peers", "node key", "home box", "home.example", "config"} {
		if !strings.Contains(body, want) {
			t.Errorf("peers pane missing %q", want)
		}
	}
	// The pinned peer must not offer a Remove control.
	if strings.Count(body, "value=\"remove\"") != 0 {
		t.Error("pinned peer should not be removable")
	}

	// Add a UI peer through the handler.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/settings/peers",
		strings.NewReader(url.Values{"action": {"add"}, "url": {"vps.example"}, "name": {"vps"}}.Encode()))
	req.Header.Set("content-type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
	d.EditPeers(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("EditPeers add: status %d", rec.Code)
	}

	body = getSettings(d, tok, "peers")
	if !strings.Contains(body, "vps.example") || !strings.Contains(body, "value=\"remove\"") {
		t.Errorf("UI-added peer should render with a Remove control; body:\n%s", body)
	}
}

// A non-owner (member or read-only) session can't reach the peers pane: the pane
// falls back to general and the nav link is hidden.
func TestPeersPaneOwnerOnly(t *testing.T) {
	d, sessions, _ := ownerDash(t)
	strangerPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	tok := sessions.Adopt(&session.Session{Pubkey: strangerPK})

	body := getSettings(d, tok, "peers")
	if strings.Contains(body, "Federation peers") {
		t.Error("non-owner must not see the peers pane")
	}
	if strings.Contains(body, "href=\"/settings?p=peers\"") {
		t.Error("non-owner must not see the peers nav link")
	}
}
