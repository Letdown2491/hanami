package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	khatrublossom "github.com/fiatjaf/khatru/blossom"

	"hanami/internal/folders"
	"hanami/internal/privatelist"
	"hanami/internal/session"
)

// The library view renders folders and private files supplied by the (injected)
// hydrator, proving the fetch → parse → render pipeline for both, offline.
func TestLibraryRendersFoldersAndPrivate(t *testing.T) {
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)

	size := int64(42)
	d.WithHydrator(func(ctx context.Context, relays []string, pubkey string, decrypt privatelist.DecryptFunc, passKey []byte) ([]folders.Folder, privatelist.PrivateList) {
		return []folders.Folder{
				{Path: "music", Name: "Music", SHAs: []string{"aa", "bb"}, Visibility: "private"},
			},
			privatelist.PrivateList{
				Entries: []privatelist.PrivateEntry{
					{SHA256: "cc11", Name: "secret.pdf", Type: "application/pdf", Size: &size},
				},
			}
	})

	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)
	if _, err := sessions.ConnectReadOnly(context.Background(), npub); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "text/html")
	d.ServeIndex(rec, authReq(d, req))

	body := rec.Body.String()
	for _, want := range []string{"Folders", "Music", "🔒", "2 items", "secret.pdf", "1 private"} {
		if !strings.Contains(body, want) {
			t.Errorf("library HTML missing %q", want)
		}
	}
}

// The Private view (?kind=private) lists encrypted files, including one filed
// into a folder, and does NOT render folder cards (regression: it used to fall
// through to root behavior, showing folders and hiding foldered private files).
func TestPrivateViewShowsFolderedFiles(t *testing.T) {
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)

	size := int64(9)
	d.WithHydrator(func(ctx context.Context, relays []string, pubkey string, decrypt privatelist.DecryptFunc, passKey []byte) ([]folders.Folder, privatelist.PrivateList) {
		return []folders.Folder{
				{Path: "Books", Name: "Books", SHAs: []string{"pub1"}},
			},
			privatelist.PrivateList{
				Entries: []privatelist.PrivateEntry{
					{SHA256: "cc22", Name: "diary.txt", Type: "text/plain", Size: &size, FolderPath: "Books"},
				},
			}
	})

	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)
	if _, err := sessions.ConnectReadOnly(context.Background(), npub); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/?kind=private", nil)
	req.Header.Set("Accept", "text/html")
	d.ServeIndex(rec, authReq(d, req))

	body := rec.Body.String()
	if !strings.Contains(body, "diary.txt") {
		t.Errorf("private view should show the foldered private file; got\n%s", body)
	}
	// No folder cards in the grid (the glyph element, not the CSS class).
	if strings.Contains(body, `<span class="folder-glyph">`) {
		t.Error("private view should not render folder cards")
	}
}

// The Clear-selection href must be a well-formed query even at the root view,
// where viewHref returns a bare "/" (regression: it became "/&partial=1", a
// path, so Clear rendered the whole page into the grid).
func TestClearHrefWellFormedAtRoot(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	d.WithHydrator(func(context.Context, []string, string, privatelist.DecryptFunc, []byte) ([]folders.Folder, privatelist.PrivateList) {
		return nil, privatelist.PrivateList{}
	})
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)
	_, _ = sessions.ConnectReadOnly(context.Background(), npub)

	rec := httptest.NewRecorder()
	d.ServeIndex(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/", nil)))
	body := rec.Body.String()
	if !strings.Contains(body, `href="/?partial=1"`) {
		t.Error("root ClearHref should be /?partial=1")
	}
	if strings.Contains(body, "/&partial=1") {
		t.Error("ClearHref must not be the malformed /&partial=1")
	}
}

// A page-1 partial (Clear / refreshGrid) is an in-place grid reset, so it must
// still include folder cells, an infinite-scroll append (page ≥ 2) does not.
func TestPartialPageOneKeepsFolders(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, store := testDash(t, sessions)
	d.WithHydrator(func(context.Context, []string, string, privatelist.DecryptFunc, []byte) ([]folders.Folder, privatelist.PrivateList) {
		return []folders.Folder{{Path: "Music", Name: "Music", SHAs: []string{"aa"}}}, privatelist.PrivateList{}
	})
	// a loose file so the grid isn't empty
	sha := "4444444444444444444444444444444444444444444444444444444444444444"
	_ = store.StoreBlob(context.Background(), sha, "", []byte("x"))
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	_ = store.Keep(context.Background(), khatrublossom.BlobDescriptor{SHA256: sha, Size: 1, Type: "text/plain"}, pk)
	npub, _ := nip19.EncodePublicKey(pk)
	_, _ = sessions.ConnectReadOnly(context.Background(), npub)

	rec := httptest.NewRecorder()
	d.ServeIndex(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/?partial=1", nil)))
	if !strings.Contains(rec.Body.String(), "Music") {
		t.Error("page-1 partial should include folder cells (Music missing)")
	}
}
