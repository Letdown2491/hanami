package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	khatrublossom "github.com/fiatjaf/khatru/blossom"

	"hanami/internal/blobstore"
	"hanami/internal/config"
	"hanami/internal/folders"
	"hanami/internal/privatelist"
	"hanami/internal/session"
)

// authReq attaches the current session's cookie to r, so it passes the per-
// request auth gate (ForRequest / the authed wrapper) that production requests
// carry. Handler-level tests that call handlers directly don't need it.
func authReq(d *Dashboard, r *http.Request) *http.Request {
	// Tests establish a single session; bind the request to it.
	if ss := d.sessions.Sessions(); len(ss) > 0 {
		r.AddCookie(&http.Cookie{Name: session.CookieName, Value: ss[0].Token})
	}
	return r
}

// readonlySession installs a signer-less browsing session for npub. It stands in
// for the retired ConnectReadOnly (a session with a pubkey but no signer, so it
// can browse but not upload). Adopt skips discovery, which is a no-op here anyway
// since these tests wire stub discoverers.
func readonlySession(t *testing.T, sessions *session.Manager, npub string) string {
	t.Helper()
	_, v, err := nip19.Decode(npub)
	if err != nil {
		t.Fatal(err)
	}
	pk, _ := v.(string)
	return sessions.Adopt(&session.Session{Pubkey: pk})
}

func testDash(t *testing.T, sessions *session.Manager) (*Dashboard, *blobstore.Store) {
	t.Helper()
	dir := t.TempDir()
	store, err := blobstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// httptest.NewRequest defaults the Host to "example.com"; allow it so the
	// host-guard middleware doesn't 403 requests that flow through Wrap.
	cfg := &config.Config{ServiceURL: "http://localhost:8787", AllowPublicReads: true, RedundancyTarget: 3, DataDir: dir, AllowedHosts: []string{"example.com"}}
	return New(cfg, store, sessions, nil), store
}

// Signed out: "/" renders the sign-in page with the server's own stats.
func TestSignInPageWhenSignedOut(t *testing.T) {
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "text/html")
	Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}), d).ServeHTTP(rec, authReq(d, req))

	body := rec.Body.String()
	for _, want := range []string{"hanami", "Sign in with Nostr", "bunker://", "/nip07", "members"} {
		if !strings.Contains(body, want) {
			t.Errorf("sign-in page missing %q", want)
		}
	}
}

// Signed in (read-only, no remote servers): "/" renders the library with the
// local store's blobs, marked local. No network, servers list is empty.
func TestLibraryViewWhenSignedIn(t *testing.T) {
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	d, store := testDash(t, sessions)

	// Seed a local blob.
	ctx := context.Background()
	body := []byte("library fixture")
	sha := "2222222222222222222222222222222222222222222222222222222222222222"
	if err := store.StoreBlob(ctx, sha, "", body); err != nil {
		t.Fatal(err)
	}
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	if err := store.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Size: len(body), Type: "text/plain"}, pk); err != nil {
		t.Fatal(err)
	}

	// Drive-only: a blob shows in the main view only when a drive node references it.
	// Seed it as a loose (root) public file so it's a library item, not Unindexed.
	d.WithDrive(driveTreeFromLegacy(
		[]folders.Folder{{Path: "", SHAs: []string{sha}}},
		privatelist.PrivateList{},
	))

	// Sign in read-only (stub discoverer → no remote servers).
	npub, _ := nip19.EncodePublicKey(pk)
	readonlySession(t, sessions, npub)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "text/html")
	d.ServeIndex(rec, authReq(d, req))

	body2 := rec.Body.String()
	for _, want := range []string{"All Files", "Sign out", "/settings", sha[:12], "1 file", "This server",
		`id="modal"`, "/view?sha=" + sha, `id="i-` + sha} {
		if !strings.Contains(body2, want) {
			t.Errorf("library page missing %q", want)
		}
	}
}

// The details modal renders metadata + a share URL for a local blob.
func TestViewModalRendersDetails(t *testing.T) {
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	d, store := testDash(t, sessions)

	ctx := context.Background()
	body := []byte("modal fixture")
	sha := "3333333333333333333333333333333333333333333333333333333333333333"
	if err := store.StoreBlob(ctx, sha, "", body); err != nil {
		t.Fatal(err)
	}
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	if err := store.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Size: len(body), Type: "text/plain"}, pk); err != nil {
		t.Fatal(err)
	}
	// Drive-only: the blob is a library item only via a drive node (loose public file).
	d.WithDrive(driveTreeFromLegacy(
		[]folders.Folder{{Path: "", SHAs: []string{sha}}},
		privatelist.PrivateList{},
	))
	npub, _ := nip19.EncodePublicKey(pk)
	readonlySession(t, sessions, npub)

	rec := httptest.NewRecorder()
	d.View(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/view?sha="+sha, nil)))

	got := rec.Body.String()
	// service_url is loopback (localhost:8787), so the built-in "This server"
	// link falls back to the origin the request arrived on (httptest defaults the
	// Host to example.com), guaranteeing a reachable link instead of a possibly
	// stale/misconfigured service_url.
	for _, want := range []string{"modal-card", sha, "This server", "http://example.com/" + sha, "Size"} {
		if !strings.Contains(got, want) {
			t.Errorf("view modal missing %q\n%s", want, got)
		}
	}
}

// When service_url is a real public URL, the "This server" link uses it (the
// canonical, shareable URL), not the per-request origin.
func TestViewLocationUsesPublicServiceURL(t *testing.T) {
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	dir := t.TempDir()
	store, err := blobstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{ServiceURL: "https://files.example.com", AllowPublicReads: true, RedundancyTarget: 3, DataDir: dir, AllowedHosts: []string{"example.com"}}
	d := New(cfg, store, sessions, nil)

	ctx := context.Background()
	sha := "4444444444444444444444444444444444444444444444444444444444444444"
	if err := store.StoreBlob(ctx, sha, "", []byte("x")); err != nil {
		t.Fatal(err)
	}
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	if err := store.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Size: 1, Type: "text/plain"}, pk); err != nil {
		t.Fatal(err)
	}
	// Drive-only: the blob is a library item only via a drive node (loose public file).
	d.WithDrive(driveTreeFromLegacy(
		[]folders.Folder{{Path: "", SHAs: []string{sha}}},
		privatelist.PrivateList{},
	))
	npub, _ := nip19.EncodePublicKey(pk)
	readonlySession(t, sessions, npub)

	rec := httptest.NewRecorder()
	d.View(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/view?sha="+sha, nil)))
	got := rec.Body.String()
	if !strings.Contains(got, "https://files.example.com/"+sha) {
		t.Errorf("public service_url not used for the This server link\n%s", got)
	}
	if strings.Contains(got, "http://example.com/"+sha) {
		t.Error("used the request origin instead of a real public service_url")
	}
}

func TestLogoutClearsSession(t *testing.T) {
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)
	readonlySession(t, sessions, npub)
	if len(sessions.Sessions()) == 0 {
		t.Fatal("expected a session")
	}

	// Logout resolves which session to end from the request's cookie.
	rec := httptest.NewRecorder()
	d.Logout(rec, authReq(d, httptest.NewRequest(http.MethodPost, "/logout", nil)))
	if len(sessions.Sessions()) != 0 {
		t.Error("logout should clear the session")
	}
	if rec.Code != http.StatusSeeOther {
		t.Errorf("logout status = %d, want 303", rec.Code)
	}

	// GET must not mutate, it's CSRF-triggerable via <img src>.
	sessions.Adopt(&session.Session{Pubkey: pk})
	rec = httptest.NewRecorder()
	d.Logout(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/logout", nil)))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET logout status = %d, want 405", rec.Code)
	}
	if len(sessions.Sessions()) == 0 {
		t.Error("GET logout must not clear the session")
	}
}

// helm.js still served, and blob paths still pass through to the relay.
func TestWrapRoutingIntact(t *testing.T) {
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	reached := false
	relay := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true })
	h := Wrap(relay, d)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/deadbeef", nil)))
	if !reached {
		t.Error("blob path should pass through to the relay")
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/helm.js", nil)))
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("content-type"), "javascript") {
		t.Errorf("helm.js not served: code=%d", rec.Code)
	}
}

func TestViewBackURIStripsPagination(t *testing.T) {
	cases := map[string]string{
		"/?page=2&partial=1":            "/",
		"/?path=Books&page=3&partial=1": "/?path=Books",
		"/?kind=image&sort=size&page=2": "/?kind=image&sort=size",
		"/":                             "/",
		"/?path=Music":                  "/?path=Music",
	}
	for in, want := range cases {
		u, _ := url.Parse(in)
		if got := viewBackURI(u); got != want {
			t.Errorf("viewBackURI(%q) = %q, want %q", in, got, want)
		}
	}
}
