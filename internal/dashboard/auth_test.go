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

func signNIP98(t *testing.T, d *Dashboard, sk, u string) []byte {
	t.Helper()
	ev := &nostr.Event{
		Kind:      nip98Kind,
		CreatedAt: nostr.Now(),
		Content:   "",
		Tags:      nostr.Tags{{"u", u}, {"method", "POST"}, {"challenge", d.nonces.issue()}},
	}
	if err := ev.Sign(sk); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(ev)
	return b
}

func nip07Dash(t *testing.T, memberNpub string) (*Dashboard, *session.Manager) {
	t.Helper()
	dir := t.TempDir()
	cfg := memberConfig(t, dir, memberNpub) // from actions_test.go
	store, err := blobstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	return New(cfg, store, sessions, nil), sessions
}

// The challenge returns a "please sign" response: H-Nostr-Sign + an unsigned
// NIP-98 template bound to /nip07/verify.
func TestNIP07Challenge(t *testing.T) {
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)
	d, _ := nip07Dash(t, npub)

	req := httptest.NewRequest(http.MethodPost, "http://host.test/nip07", nil)
	rec := httptest.NewRecorder()
	d.NIP07Challenge(rec, authReq(d, req))

	if rec.Header().Get("H-Nostr-Sign") != "/nip07/verify" {
		t.Errorf("missing/incorrect H-Nostr-Sign: %q", rec.Header().Get("H-Nostr-Sign"))
	}
	var tmpl map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &tmpl); err != nil {
		t.Fatalf("challenge body is not valid JSON: %v", err)
	}
	if tmpl["kind"].(float64) != nip98Kind {
		t.Errorf("template kind = %v, want 27235", tmpl["kind"])
	}
}

// verify: a member's signed event establishes the session and redirects home.
func TestNIP07VerifyMemberSucceeds(t *testing.T) {
	sk := nostr.GeneratePrivateKey()
	pk, _ := nostr.GetPublicKey(sk)
	npub, _ := nip19.EncodePublicKey(pk)
	d, sessions := nip07Dash(t, npub)

	body := signNIP98(t, d, sk, "http://host.test/nip07/verify")
	req := httptest.NewRequest(http.MethodPost, "http://host.test/nip07/verify", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	d.NIP07Verify(rec, authReq(d, req))

	if got := rec.Header().Get("H-Redirect"); got != "/" {
		t.Fatalf("H-Redirect = %q, want / (member should be signed in)", got)
	}
	if ss := sessions.Sessions(); len(ss) != 1 || ss[0].Pubkey != pk {
		t.Fatal("session not established for the member")
	}
}

func TestNIP07VerifyNonMemberRejected(t *testing.T) {
	memberPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	d, sessions := nip07Dash(t, memberNpub)

	outsiderSK := nostr.GeneratePrivateKey()
	body := signNIP98(t, d, outsiderSK, "http://host.test/nip07/verify")
	req := httptest.NewRequest(http.MethodPost, "http://host.test/nip07/verify", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	d.NIP07Verify(rec, authReq(d, req))

	if got := rec.Header().Get("H-Redirect"); got != "/?e=member" {
		t.Errorf("H-Redirect = %q, want /?e=member", got)
	}
	if len(sessions.Sessions()) != 0 {
		t.Error("non-member must not get a session")
	}
}

func TestNIP07VerifyWrongEndpointRejected(t *testing.T) {
	sk := nostr.GeneratePrivateKey()
	pk, _ := nostr.GetPublicKey(sk)
	npub, _ := nip19.EncodePublicKey(pk)
	d, sessions := nip07Dash(t, npub)

	// Signed for a different host → replay protection rejects it.
	body := signNIP98(t, d, sk, "http://evil.example/nip07/verify")
	req := httptest.NewRequest(http.MethodPost, "http://host.test/nip07/verify", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	d.NIP07Verify(rec, authReq(d, req))

	if got := rec.Header().Get("H-Redirect"); got != "/?e=auth" {
		t.Errorf("H-Redirect = %q, want /?e=auth", got)
	}
	if len(sessions.Sessions()) != 0 {
		t.Error("wrong-endpoint event must not get a session")
	}
}

// A captured signed challenge works at most once: the second POST of the identical
// event is rejected (the server-issued nonce was consumed), so a leaked event can't be
// replayed within the freshness window to mint a second session.
func TestNIP07VerifyRejectsReplay(t *testing.T) {
	sk := nostr.GeneratePrivateKey()
	pk, _ := nostr.GetPublicKey(sk)
	npub, _ := nip19.EncodePublicKey(pk)
	d, _ := nip07Dash(t, npub)

	body := signNIP98(t, d, sk, "http://host.test/nip07/verify")
	post := func() string {
		req := httptest.NewRequest(http.MethodPost, "http://host.test/nip07/verify", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		d.NIP07Verify(rec, authReq(d, req))
		return rec.Header().Get("H-Redirect")
	}
	if got := post(); got != "/" {
		t.Fatalf("first sign-in should succeed, got %q", got)
	}
	if got := post(); got != "/?e=auth" {
		t.Errorf("replay of the same signed challenge must be rejected, got %q", got)
	}
}

// The sign-request body escapes &, <, > so it survives helm's HTML processing.
func TestSignRequestBodyEscaped(t *testing.T) {
	out := string(signRequestBody(map[string]any{"content": "<a>&</a>"}))
	if strings.ContainsAny(out, "<>&") {
		t.Errorf("raw <>& must not appear in the sign body: %s", out)
	}
	if !strings.Contains(out, "\\u003c") || !strings.Contains(out, "\\u0026") {
		t.Errorf("expected \\uXXXX escapes: %s", out)
	}
}
