package blossom

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/signer"
)

func testSigner(t *testing.T) signer.Signer {
	t.Helper()
	s, err := signer.NewLocal(nostr.GeneratePrivateKey())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The auth token is Base64url (no padding) and carries the BUD-11 required
// fields: kind 24242, a human-readable content, t verb, expiration, server, x.
func TestAuthHeaderIsBUD11Compliant(t *testing.T) {
	s := testSigner(t)
	hdr, err := AuthHeader(context.Background(), s, "delete", "https://CDN.Example.com/", "abc123")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hdr, "Nostr ") {
		t.Fatalf("scheme = %q, want 'Nostr '", hdr[:6])
	}
	tok := strings.TrimPrefix(hdr, "Nostr ")
	// Standard base64 — the form the reference server (khatru) + client
	// (blossom-client-sdk) use. See the encoding note in auth.go.
	raw, err := base64.StdEncoding.DecodeString(tok)
	if err != nil {
		t.Fatalf("token is not valid base64: %v", err)
	}
	var ev nostr.Event
	if err := json.Unmarshal(raw, &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Kind != 24242 {
		t.Errorf("kind = %d, want 24242", ev.Kind)
	}
	if strings.TrimSpace(ev.Content) == "" {
		t.Error("content must be a human-readable purpose string")
	}
	tag := func(k string) string {
		for _, tg := range ev.Tags {
			if len(tg) >= 2 && tg[0] == k {
				return tg[1]
			}
		}
		return ""
	}
	if tag("t") != "delete" {
		t.Errorf("t = %q, want delete", tag("t"))
	}
	if tag("x") != "abc123" {
		t.Errorf("x = %q, want abc123", tag("x"))
	}
	if tag("server") != "cdn.example.com" {
		t.Errorf("server = %q, want lowercase bare domain", tag("server"))
	}
	if tag("expiration") == "" {
		t.Error("expiration tag missing (NIP-40)")
	}
	if ok, _ := ev.CheckSignature(); !ok {
		t.Error("token signature invalid")
	}
}

func TestHasBlobPresentAbsentUnreachable(t *testing.T) {
	sha := "b1674191a88ec5cdd733e4240a81803105dc412d6c6708d53ab94fc248f4f553"
	sunsetStr := "Wed, 11 Nov 2026 11:11:11 GMT"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead {
			t.Errorf("expected HEAD, got %s", r.Method)
		}
		switch r.URL.Path {
		case "/" + sha:
			w.Header().Set("sunset", sunsetStr)
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	ctx := context.Background()

	// Present + Sunset parsed.
	present, sunset, err := HasBlob(ctx, srv.URL, sha)
	if err != nil || !present {
		t.Fatalf("present=%v err=%v, want present, no error", present, err)
	}
	if want, _ := http.ParseTime(sunsetStr); !sunset.Equal(want) {
		t.Errorf("sunset = %v, want %v", sunset, want)
	}

	// Confirmed absent (server answered 404) → (false, nil).
	absent, _, err := HasBlob(ctx, srv.URL, "0000000000000000000000000000000000000000000000000000000000000000")
	if err != nil || absent {
		t.Errorf("absent=%v err=%v, want (false, nil)", absent, err)
	}

	// Unreachable server → error (unknown, NOT a confirmed gap).
	srv.Close()
	_, _, err = HasBlob(ctx, srv.URL, sha)
	if err == nil {
		t.Error("unreachable server should return an error, not a confirmed absence")
	}
	_ = time.Second
}
