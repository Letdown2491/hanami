package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/folders"
	"hanami/internal/privatelist"
	"hanami/internal/session"
)

func postPrivateDelete(t *testing.T, d *Dashboard, sha string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/app/private-delete", strings.NewReader("sha="+sha))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	d.DeletePrivate(rec, authReq(d, req))
	return rec
}

func TestPrivateDeleteRequiresSigner(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)
	_, _ = sessions.ConnectReadOnly(context.Background(), npub) // no signer

	if rec := postPrivateDelete(t, d, opSha); rec.Code != http.StatusForbidden {
		t.Errorf("no-signer private delete = %d, want 403", rec.Code)
	}
}

func TestPrivateDeleteBadSha(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	signerSession(t, sessions)
	if rec := postPrivateDelete(t, d, "not-a-sha"); rec.Code != http.StatusBadRequest {
		t.Errorf("bad sha = %d, want 400", rec.Code)
	}
}

func TestPrivateDeleteNoList(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions) // nil pool → no legacy list, no relays
	signerSession(t, sessions)
	// New-format deletes don't require a legacy list, so deleting a not-present
	// private file is a graceful no-op (a plain-form redirect), not a 404.
	if rec := postPrivateDelete(t, d, opSha); rec.Code != http.StatusSeeOther {
		t.Errorf("delete with no list = %d, want 303 (graceful no-op)", rec.Code)
	}
}

// A private file's menu offers Delete (via /app/private-delete) and Rename (its
// name lives in the encrypted kind:30064 event), but not the public-only ops
// (mirror/copy/move don't apply to encrypted blobs held in public folders).
func TestPrivateItemMenu(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	signerSession(t, sessions)
	d.hydrate = func(context.Context, []string, string, privatelist.DecryptFunc, []byte) ([]folders.Folder, privatelist.PrivateList) {
		return nil, privatelist.PrivateList{Entries: []privatelist.PrivateEntry{{SHA256: opSha, Name: "secret.pdf"}}}
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "text/html")
	d.ServeIndex(rec, authReq(d, req))

	body := rec.Body.String()
	if !strings.Contains(body, "/app/private-delete") {
		t.Error("private item should offer /app/private-delete")
	}
	// Rename now applies to private files (re-encrypts the name into kind:30064):
	// the row carries a /rename href for this sha.
	if !strings.Contains(body, "/rename?") || !strings.Contains(body, "sha="+opSha) {
		t.Errorf("private item should offer rename; got\n%s", body)
	}
	// But move/copy stay public-only.
	if strings.Contains(body, "/move?") {
		t.Error("private item should not offer move")
	}
}
