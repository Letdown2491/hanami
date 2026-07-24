package dashboard

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	khatrublossom "github.com/fiatjaf/khatru/blossom"

	"hanami/internal/blobstore"
	"hanami/internal/config"
	"hanami/internal/folders"
	"hanami/internal/privatelist"
	"hanami/internal/session"
)

// benchLibrary seeds a signed-in dashboard whose drive holds n loose public files
// (each Kept in the local store with a name + type), warms the view cache, and
// returns the dashboard so a render benchmark can hit the hot path. It exercises
// the R-F1 (name/type memoization) and R-F2 (page-window materialization) changes
// end to end through ServeIndex.
func benchLibrary(b *testing.B, n int) (*Dashboard, string) {
	b.Helper()
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	dir := b.TempDir()
	store, err := blobstore.Open(dir)
	if err != nil {
		b.Fatal(err)
	}
	cfg := &config.Config{ServiceURL: "http://localhost:8787", AllowPublicReads: true, RedundancyTarget: 3, DataDir: dir, AllowedHosts: []string{"example.com"}}
	d := New(cfg, store, sessions, nil)

	ctx := context.Background()
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	types := []string{"image/jpeg", "video/mp4", "application/pdf", "text/plain", "application/zip"}
	exts := []string{"jpg", "mp4", "pdf", "txt", "zip"}

	root := folders.Folder{Path: ""}
	for i := 0; i < n; i++ {
		sha := fmt.Sprintf("%064x", i)
		body := []byte(fmt.Sprintf("blob-%d", i))
		if err := store.StoreBlob(ctx, sha, "", body); err != nil {
			b.Fatal(err)
		}
		typ := types[i%len(types)]
		if err := store.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Size: len(body), Type: typ}, pk); err != nil {
			b.Fatal(err)
		}
		name := fmt.Sprintf("file-%05d.%s", (i*2654435761)%n, exts[i%len(exts)]) // scrambled so sort does real work
		root.SHAs = append(root.SHAs, sha)
		root.Files = append(root.Files, folders.FolderFile{SHA: sha, Name: name})
	}
	d.WithDrive(driveTreeFromLegacy([]folders.Folder{root}, privatelist.PrivateList{}))

	npub, _ := nip19.EncodePublicKey(pk)
	_, v, _ := nip19.Decode(npub)
	sessions.Adopt(&session.Session{Pubkey: v.(string)})

	// Warm the cache (first render hydrates + memoizes).
	warm := httptest.NewRecorder()
	d.ServeIndex(warm, authReq(d, httptest.NewRequest(http.MethodGet, "/", nil)))
	if warm.Code != http.StatusOK {
		b.Fatalf("warm render: %d", warm.Code)
	}
	return d, sessions.Sessions()[0].Token
}

func renderPage(d *Dashboard, token string, page int, partial bool) *httptest.ResponseRecorder {
	url := "/"
	if page > 1 || partial {
		url = fmt.Sprintf("/?page=%d", page)
		if partial {
			url += "&partial=1"
		}
	}
	req := httptest.NewRequest(http.MethodGet, url, nil)
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: token})
	rec := httptest.NewRecorder()
	d.ServeIndex(rec, req)
	return rec
}

// BenchmarkLibraryPage1 renders the first page of an N-file view (warm cache).
func BenchmarkLibraryPage1(b *testing.B) {
	for _, n := range []int{1000, 10000} {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			d, token := benchLibrary(b, n)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				rec := renderPage(d, token, 1, false)
				if rec.Code != http.StatusOK {
					b.Fatalf("page1: %d", rec.Code)
				}
			}
		})
	}
}

// BenchmarkLibraryFullScroll renders every page of an N-file view once (a full
// infinite-scroll of the whole library), the case that was O(N^2).
func BenchmarkLibraryFullScroll(b *testing.B) {
	for _, n := range []int{1000, 10000} {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			d, token := benchLibrary(b, n)
			pages := (n + pageSize - 1) / pageSize
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				for p := 1; p <= pages; p++ {
					rec := renderPage(d, token, p, p > 1)
					if rec.Code != http.StatusOK {
						b.Fatalf("page %d: %d", p, rec.Code)
					}
				}
			}
		})
	}
}
