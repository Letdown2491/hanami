package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"hanami/internal/session"
	"hanami/internal/shares"
)

// The instance sharing policy (public-reads override + share master switch) flips
// at runtime and survives a "restart" (reload from instance.json).
func TestInstancePrefsPersistAndReload(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)

	// Defaults: testDash seeds AllowPublicReads=true; sharing is on.
	if !d.cfg.AllowPublicReadsNow() || !d.sharingOn() {
		t.Fatalf("defaults: publicReads=%v sharing=%v, want both true", d.cfg.AllowPublicReadsNow(), d.sharingOn())
	}

	d.setPublicReads(false)
	d.setSharingEnabled(false)
	if d.cfg.AllowPublicReadsNow() || d.sharingOn() {
		t.Fatalf("after off: publicReads=%v sharing=%v, want both false", d.cfg.AllowPublicReadsNow(), d.sharingOn())
	}

	// Simulate a restart: reset the live values, then reload from disk.
	d.cfg.SetAllowPublicReads(true)
	d.shareOn.Store(true)
	d.loadInstancePrefs()
	if d.cfg.AllowPublicReadsNow() || d.sharingOn() {
		t.Errorf("after reload: publicReads=%v sharing=%v, want both false (persisted)", d.cfg.AllowPublicReadsNow(), d.sharingOn())
	}
}

// The master switch off makes an existing, still-valid share link stop resolving.
func TestSharingSwitchGatesExistingLinks(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	sh, err := d.shares.Create(shares.Share{Owner: "owner", SHA: "aa", Key: "k", IV: "i", Name: "f.txt", Created: time.Now().Unix()})
	if err != nil {
		t.Fatal(err)
	}
	route := func(p string) int {
		rec := httptest.NewRecorder()
		d.ShareRoute(rec, httptest.NewRequest(http.MethodGet, p, nil))
		return rec.Code
	}
	if code := route("/s/" + sh.ID); code != http.StatusOK {
		t.Errorf("landing while sharing on = %d, want 200", code)
	}
	d.setSharingEnabled(false)
	if code := route("/s/" + sh.ID); code != http.StatusGone {
		t.Errorf("landing while sharing off = %d, want 410", code)
	}
	if code := route("/s/" + sh.ID + "/raw"); code != http.StatusGone {
		t.Errorf("raw while sharing off = %d, want 410", code)
	}
}

// Toggling only the sharing switch must not persist an allow_public_reads
// override, so a later config.toml edit to that field is still respected.
func TestSharingToggleDoesNotFreezePublicReads(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions) // cfg.AllowPublicReads=true (field), no runtime override

	d.setSharingEnabled(false) // toggle an UNRELATED setting

	b, err := os.ReadFile(d.instancePrefsPath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "allow_public_reads") {
		t.Errorf("toggling sharing must not write a public-reads override; instance.json = %s", b)
	}

	// Simulate an operator editing config.toml to false and restarting: with no
	// sticky override, the new config value must win.
	d.cfg.AllowPublicReads = false
	d.loadInstancePrefs()
	if d.cfg.AllowPublicReadsNow() {
		t.Error("a config edit to allow_public_reads=false should be respected (no sticky override)")
	}
}
