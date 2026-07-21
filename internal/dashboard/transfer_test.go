package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/blobstore"
	"hanami/internal/folders"
	"hanami/internal/privatelist"
	"hanami/internal/session"
	"hanami/internal/signer"
)

// The Copy picker lists destinations with their current status and is a form
// with checkboxes (not an auto-fire action).
func TestCopyPickerRenders(t *testing.T) {
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	sgn, _ := signer.NewLocal(memberSK)

	dir := t.TempDir()
	cfg := memberConfig(t, dir, memberNpub)
	store, _ := blobstore.Open(dir)
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	sessions.Adopt(&session.Session{Pubkey: memberPK, Signer: sgn}) // no remote servers → fast
	d := New(cfg, store, sessions, nil)

	// Seed a local blob so the built-in row shows "has it".
	sha := seedBlob(t, d, store, memberPK, []byte("copy me"), "text/plain")
	// Drive-only: placement comes from the library, which keeps only drive-known
	// blobs. Seed the blob as a loose (root) public file so it's found locally.
	d.WithDrive(driveTreeFromLegacy(
		[]folders.Folder{{Path: "", SHAs: []string{sha}}},
		privatelist.PrivateList{},
	))

	rec := httptest.NewRecorder()
	d.Copy(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/copy?sha="+sha, nil)))
	body := rec.Body.String()
	for _, want := range []string{"Copy", "This server", `type="checkbox"`, "/app/mirror", "has it",
		`name="refresh"`} { // carries the grid-refresh href through to the mirror result
		if !strings.Contains(body, want) {
			t.Errorf("copy picker missing %q\n%s", want, body)
		}
	}
}

func TestCopyRequiresSigner(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)
	readonlySession(t, sessions, npub)

	rec := httptest.NewRecorder()
	d.Copy(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/copy?sha="+opSha, nil)))
	if rec.Code != http.StatusForbidden {
		t.Errorf("copy without signer = %d, want 403", rec.Code)
	}
}
