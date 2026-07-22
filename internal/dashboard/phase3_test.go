package dashboard

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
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

// ownerMemberDash builds a dashboard whose owner is ownerNpub and whose member
// whitelist is memberNpubs, so a distinct (non-owner) member can be exercised.
func ownerMemberDash(t *testing.T, ownerNpub string, memberNpubs ...string) (*Dashboard, *session.Manager) {
	t.Helper()
	dir := t.TempDir()
	quoted := make([]string, len(memberNpubs))
	for i, m := range memberNpubs {
		quoted[i] = `"` + m + `"`
	}
	toml := "data_dir = \"" + filepath.ToSlash(dir) + "\"\nservice_url = \"http://local\"\n" +
		"owner_npub = \"" + ownerNpub + "\"\nmembers = [" + strings.Join(quoted, ", ") + "]\nallow_public_reads = true\n"
	p := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(p, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	store, err := blobstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	return New(cfg, store, sessions, nil), sessions
}

// Phase 3: the sign-in gate is IsMember, so a whitelisted npub that is NOT the
// owner can sign in.
func TestNIP07VerifyNonOwnerMemberSucceeds(t *testing.T) {
	ownerPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)

	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)

	d, sessions := ownerMemberDash(t, ownerNpub, memberNpub)

	body := signNIP98(t, d, memberSK, "http://host.test/nip07/verify")
	req := httptest.NewRequest(http.MethodPost, "http://host.test/nip07/verify", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	d.NIP07Verify(rec, authReq(d, req))

	if got := rec.Header().Get("H-Redirect"); got != "/" {
		t.Fatalf("H-Redirect = %q, want / (a whitelisted member should sign in)", got)
	}
	if ss := sessions.Sessions(); len(ss) != 1 || ss[0].Pubkey != memberPK {
		t.Fatal("session not established for the non-owner member")
	}
}

// A key that is neither owner nor member is still rejected.
func TestNIP07VerifyStrangerRejected(t *testing.T) {
	ownerPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)
	d, sessions := ownerMemberDash(t, ownerNpub) // no extra members

	strangerSK := nostr.GeneratePrivateKey()
	body := signNIP98(t, d, strangerSK, "http://host.test/nip07/verify")
	req := httptest.NewRequest(http.MethodPost, "http://host.test/nip07/verify", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	d.NIP07Verify(rec, authReq(d, req))

	if got := rec.Header().Get("H-Redirect"); got != "/?e=member" {
		t.Errorf("H-Redirect = %q, want /?e=member", got)
	}
	if len(sessions.Sessions()) != 0 {
		t.Error("a non-member must not get a session")
	}
}

// Phase 3: the instance durability target is owner-only; a non-owner member
// cannot change it, but the owner can.
func TestSetRedundancyOwnerOnly(t *testing.T) {
	ownerSK := nostr.GeneratePrivateKey()
	ownerPK, _ := nostr.GetPublicKey(ownerSK)
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)

	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)

	d, sessions := ownerMemberDash(t, ownerNpub, memberNpub)

	sgnM, _ := signer.NewLocal(memberSK)
	memberTok := sessions.Adopt(&session.Session{Pubkey: memberPK, Signer: sgnM})
	sgnO, _ := signer.NewLocal(ownerSK)
	ownerTok := sessions.Adopt(&session.Session{Pubkey: ownerPK, Signer: sgnO})

	set := func(tok, target string) {
		req := httptest.NewRequest(http.MethodPost, "/settings/durability", strings.NewReader("target="+target))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
		d.SetRedundancy(httptest.NewRecorder(), req)
	}

	before := d.redundancyTarget()
	set(memberTok, "6")
	if got := d.redundancyTarget(); got != before {
		t.Errorf("a non-owner member changed the instance target (%d -> %d)", before, got)
	}
	set(ownerTok, "2")
	if got := d.redundancyTarget(); got != 2 {
		t.Errorf("owner failed to change the target, got %d want 2", got)
	}
}
