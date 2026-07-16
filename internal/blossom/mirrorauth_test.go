package blossom

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/nbd-wtf/go-nostr"
)

func TestParseAuth(t *testing.T) {
	s := testSigner(t)

	// A header built by AuthHeader round-trips through ParseAuth.
	hdr, err := AuthHeader(context.Background(), s, "upload", "https://ex.com", "abc123")
	if err != nil {
		t.Fatal(err)
	}
	ev, err := ParseAuth(hdr)
	if err != nil || ev == nil {
		t.Fatalf("valid header: ev=%v err=%v", ev, err)
	}
	if ev.Kind != blossomAuthKind {
		t.Errorf("kind = %d, want 24242", ev.Kind)
	}
	if ev.Tags.FindWithValue("t", "upload") == nil || ev.Tags.FindWithValue("x", "abc123") == nil {
		t.Error("verb/x tags did not survive the round-trip")
	}

	// No / non-Nostr authorization → (nil, nil) so callers can 401 "missing".
	for _, h := range []string{"", "Bearer xyz"} {
		if ev, err := ParseAuth(h); ev != nil || err != nil {
			t.Errorf("ParseAuth(%q) = (%v,%v), want (nil,nil)", h, ev, err)
		}
	}
	// Malformed token → error.
	if _, err := ParseAuth("Nostr @@@not-base64"); err == nil {
		t.Error("invalid base64 should error")
	}

	// An expired token is rejected.
	exp := &nostr.Event{
		Kind: blossomAuthKind, CreatedAt: nostr.Now(), Content: "Upload blob",
		Tags: nostr.Tags{{"t", "upload"}, {"expiration", strconv.FormatInt(int64(nostr.Now())-60, 10)}, {"x", "abc123"}},
	}
	if err := s.SignEvent(context.Background(), exp); err != nil {
		t.Fatal(err)
	}
	j, _ := json.Marshal(exp)
	if _, err := ParseAuth("Nostr " + base64.StdEncoding.EncodeToString(j)); err == nil {
		t.Error("expired token should be rejected")
	}
}
