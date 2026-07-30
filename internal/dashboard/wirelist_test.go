package dashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	khatrublossom "github.com/fiatjaf/khatru/blossom"
	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/blossom"
	"hanami/internal/signer"
)

// BUD-12 GET /list/<pubkey>: member-gated, own-list-only, sorted descending by
// upload time, with limit/cursor pagination and 400 on malformed params.
func TestListInbound(t *testing.T) {
	ownerSK := nostr.GeneratePrivateKey()
	ownerPK, _ := nostr.GetPublicKey(ownerSK)
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)
	d, _ := ownerMemberDash(t, ownerNpub)
	ownerSgn, _ := signer.NewLocal(ownerSK)

	// Three owned blobs with distinct upload times (descending order = c, b, a).
	shas := map[string]nostr.Timestamp{
		strings.Repeat("a", 64): 100,
		strings.Repeat("b", 64): 200,
		strings.Repeat("c", 64): 300,
	}
	for sha, ts := range shas {
		err := d.store.Keep(context.Background(), khatrublossom.BlobDescriptor{
			URL: "http://local/" + sha, SHA256: sha, Size: 3, Type: "text/plain", Uploaded: ts,
		}, ownerPK)
		if err != nil {
			t.Fatal(err)
		}
	}

	authHdr := func(sgn signer.Signer) string {
		h, err := blossom.AuthHeader(context.Background(), sgn, "list", "http://local", "")
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	get := func(hdr, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if hdr != "" {
			req.Header.Set("Authorization", hdr)
		}
		rec := httptest.NewRecorder()
		d.ListInbound(rec, req)
		return rec
	}
	decode := func(rec *httptest.ResponseRecorder) []khatrublossom.BlobDescriptor {
		var list []khatrublossom.BlobDescriptor
		if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
			t.Fatalf("list response is not a JSON array: %v (%s)", err, rec.Body.String())
		}
		return list
	}

	if rec := get("", "/list/"+ownerPK); rec.Code != http.StatusUnauthorized {
		t.Errorf("no auth = %d, want 401", rec.Code)
	}
	strangerSgn, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	if rec := get(authHdr(strangerSgn), "/list/"+ownerPK); rec.Code != http.StatusForbidden {
		t.Errorf("non-member = %d, want 403", rec.Code)
	}
	otherPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	if rec := get(authHdr(ownerSgn), "/list/"+otherPK); rec.Code != http.StatusForbidden {
		t.Errorf("someone else's list = %d, want 403", rec.Code)
	}
	// A token the owner signed for ANOTHER server (its host in the `server` tag)
	// is a replay and must not work here, even though the signature is valid.
	replayHdr, err := blossom.AuthHeader(context.Background(), ownerSgn, "list", "http://evil.example", "")
	if err != nil {
		t.Fatal(err)
	}
	if rec := get(replayHdr, "/list/"+ownerPK); rec.Code != http.StatusUnauthorized {
		t.Errorf("replayed cross-server token = %d, want 401", rec.Code)
	}
	// ...while a token naming this instance works. The full audience matrix
	// (aliases, own .fips name, foreign IPs behind a matching Host) is in
	// TestTokenAudienceThroughStack, which drives the real middleware chain.
	ownHdr, err := blossom.AuthHeader(context.Background(), ownerSgn, "list", "http://local", "")
	if err != nil {
		t.Fatal(err)
	}
	if rec := get(ownHdr, "/list/"+ownerPK); rec.Code != http.StatusOK {
		t.Errorf("token naming this instance = %d, want 200", rec.Code)
	}
	if rec := get(authHdr(ownerSgn), "/list/"+ownerPK+"?limit=abc"); rec.Code != http.StatusBadRequest {
		t.Errorf("malformed limit = %d, want 400", rec.Code)
	}
	if rec := get(authHdr(ownerSgn), "/list/"+ownerPK+"?cursor=nope"); rec.Code != http.StatusBadRequest {
		t.Errorf("malformed cursor = %d, want 400", rec.Code)
	}

	// Full list: all three, newest first.
	rec := get(authHdr(ownerSgn), "/list/"+ownerPK)
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	full := decode(rec)
	if len(full) != 3 || full[0].SHA256[0] != 'c' || full[1].SHA256[0] != 'b' || full[2].SHA256[0] != 'a' {
		t.Fatalf("full list wrong order/length: %+v", full)
	}

	// limit=1 → just the newest.
	page1 := decode(get(authHdr(ownerSgn), "/list/"+ownerPK+"?limit=1"))
	if len(page1) != 1 || page1[0].SHA256[0] != 'c' {
		t.Fatalf("limit=1 page: %+v", page1)
	}

	// cursor = last of page 1 → next page, cursor excluded.
	page2 := decode(get(authHdr(ownerSgn), "/list/"+ownerPK+"?limit=1&cursor="+page1[0].SHA256))
	if len(page2) != 1 || page2[0].SHA256[0] != 'b' {
		t.Fatalf("cursor page: %+v", page2)
	}

	// A vanished cursor ends the listing (no duplicate re-sends).
	gone := decode(get(authHdr(ownerSgn), "/list/"+ownerPK+"?cursor="+strings.Repeat("d", 64)))
	if len(gone) != 0 {
		t.Fatalf("vanished cursor should end the listing: %+v", gone)
	}

	// since/until filter on upload time.
	mid := decode(get(authHdr(ownerSgn), "/list/"+ownerPK+"?since=150&until=250"))
	if len(mid) != 1 || mid[0].SHA256[0] != 'b' {
		t.Fatalf("since/until window: %+v", mid)
	}
}
