package signer

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// NIP-46 puts client metadata in the FOURTH connect param, so an empty
// permissions string has to hold the third. Get the position wrong and a signer
// reads the metadata JSON as a requested-permissions list.
func TestConnectParamsPositions(t *testing.T) {
	const target, secret = "aabb", "s3cret"
	meta := ClientMetadata{Name: "Hanami", URL: "https://files.example", Image: "https://cdn.example/i.png"}

	got := connectParams(target, secret, meta)
	if len(got) != 4 {
		t.Fatalf("params = %v, want 4 elements", got)
	}
	if got[0] != target || got[1] != secret {
		t.Errorf("params[0:2] = %v, want [%s %s]", got[:2], target, secret)
	}
	if got[2] != "" {
		t.Errorf("params[2] = %q, want an empty permissions slot", got[2])
	}
	var round ClientMetadata
	if err := json.Unmarshal([]byte(got[3]), &round); err != nil {
		t.Fatalf("params[3] is not JSON: %v (%q)", err, got[3])
	}
	if round != meta {
		t.Errorf("metadata round-trip = %+v, want %+v", round, meta)
	}

	// No metadata: send the two-param form rather than trailing empty strings,
	// which a signer would otherwise see as an explicit empty permission request.
	if got := connectParams(target, secret, ClientMetadata{}); len(got) != 2 {
		t.Errorf("params without metadata = %v, want just [target secret]", got)
	}
}

func TestClientMetadataJSONOmitsEmpties(t *testing.T) {
	j := ClientMetadata{Name: "Hanami"}.json()
	if j != `{"name":"Hanami"}` {
		t.Errorf("json = %s, want only the name field", j)
	}
	if got := (ClientMetadata{}).json(); got != "" {
		t.Errorf("empty metadata json = %q, want empty", got)
	}
}

// A NIP-05 address must be REFUSED, and this is a security property rather than a
// missing feature. Older NIP-46 let a client resolve user@example.com to a signer
// via that domain's well-known document, but nothing then binds the session to a
// key the caller controls: the domain owner serves the document AND answers
// get_public_key, so they can claim to be any member, including the owner, whose
// npub is public. A bunker:// URI binds identity cryptographically, because every
// request is encrypted to the pubkey in its host.
func TestConnectBunkerRefusesNonBunkerURIs(t *testing.T) {
	for _, id := range []string{
		"me@example.com",
		"owner@attacker.tld",
		"https://example.com/bunker",
		"nostrconnect://abcd?relay=wss://r",
		"",
		"not a uri at all",
	} {
		_, err := ConnectBunker(context.Background(), "aa", id, nil, ClientMetadata{})
		if err == nil {
			t.Errorf("ConnectBunker(%q) succeeded; only bunker:// may be accepted", id)
			continue
		}
		if !errors.Is(err, ErrInvalidBunker) {
			t.Errorf("ConnectBunker(%q) = %v, want ErrInvalidBunker", id, err)
		}
	}
}
