package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	khatrublossom "github.com/fiatjaf/khatru/blossom"
	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/folders"
	"hanami/internal/privatelist"
	"hanami/internal/session"
)

// Drilling into ?path=<folder> filters files to that folder's members and shows
// breadcrumbs; the root view shows everything plus child-folder cards.
func TestFolderDrillDown(t *testing.T) {
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	d, store := testDash(t, sessions)
	ctx := context.Background()

	// Two local blobs; only shaA belongs to the "music" folder.
	shaA := "aaaa000000000000000000000000000000000000000000000000000000000000"
	shaB := "bbbb000000000000000000000000000000000000000000000000000000000000"
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	for _, sha := range []string{shaA, shaB} {
		if err := store.StoreBlob(ctx, sha, "", []byte(sha)); err != nil {
			t.Fatal(err)
		}
		if err := store.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Size: 4, Type: "text/plain"}, pk); err != nil {
			t.Fatal(err)
		}
	}

	// Drive-only: shaA lives in the "music" folder; shaB is a loose (root) public
	// file. (Drive folders are all encrypted/private, so "music" now shows locked.)
	d.WithDrive(driveTreeFromLegacy(
		[]folders.Folder{
			{Path: "music", Name: "Music", SHAs: []string{shaA}},
			{Path: "", SHAs: []string{shaB}},
		},
		privatelist.PrivateList{},
	))

	npub, _ := nip19.EncodePublicKey(pk)
	readonlySession(t, sessions, npub)

	render := func(path string) string {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/?path="+path, nil)
		req.Header.Set("Accept", "text/html")
		d.ServeIndex(rec, authReq(d, req))
		return rec.Body.String()
	}

	// Root: the loose blob + a clickable Music folder card. The foldered blob
	// (shaA) shows inside Music, not duplicated at root.
	root := render("")
	if !strings.Contains(root, shaB[:12]) {
		t.Error("root view should list the loose blob")
	}
	if strings.Contains(root, shaA[:12]) {
		t.Error("root view should not duplicate a blob that lives in a folder")
	}
	// Drive-only: a folder's path is derived from its name, so the folder named
	// "Music" is addressed by path "Music" (not the legacy lowercase "music").
	if !strings.Contains(root, `href="/?path=Music"`) {
		t.Error("root view should link into the music folder")
	}

	// Inside Music: only shaA, breadcrumb shows Music.
	inside := render("Music")
	if !strings.Contains(inside, shaA[:12]) {
		t.Error("music folder should contain blob A")
	}
	if strings.Contains(inside, shaB[:12]) {
		t.Error("music folder should NOT contain blob B")
	}
	if !strings.Contains(inside, `class="here">Music`) {
		t.Error("breadcrumb should mark the current folder segment")
	}
	// Home is the brand logo now (no "Home" breadcrumb); it must link to root.
	if !strings.Contains(inside, `class="brand" href="/"`) {
		t.Error("brand logo should link back home")
	}
}
