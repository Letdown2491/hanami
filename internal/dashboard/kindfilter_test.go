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

	"hanami/internal/blossom"
	"hanami/internal/folders"
	"hanami/internal/privatelist"
	"hanami/internal/session"
)

func seedBlob(t *testing.T, d *Dashboard, store interface {
	StoreBlob(context.Context, string, string, []byte) error
	Keep(context.Context, khatrublossom.BlobDescriptor, string) error
}, pk string, data []byte, ctype string) string {
	t.Helper()
	ctx := context.Background()
	sha := blossom.SHA256Hex(data)
	if err := store.StoreBlob(ctx, sha, "", data); err != nil {
		t.Fatal(err)
	}
	if err := store.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: sha, Size: len(data), Type: ctype}, pk); err != nil {
		t.Fatal(err)
	}
	return sha
}

func TestKindFilterAndCounts(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, store := testDash(t, sessions)
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())

	img1 := seedBlob(t, d, store, pk, []byte("jpeg-bytes-one"), "image/jpeg")
	img2 := seedBlob(t, d, store, pk, []byte("png-bytes-two"), "image/png")
	pdf := seedBlob(t, d, store, pk, []byte("pdf-bytes"), "application/pdf")

	// Drive-only: files show in the grid only via drive nodes. Seed all three as
	// loose (root) public files so the kind filter has something to filter.
	d.WithDrive(driveTreeFromLegacy(
		[]folders.Folder{{Path: "", SHAs: []string{img1, img2, pdf}}},
		privatelist.PrivateList{},
	))

	npub, _ := nip19.EncodePublicKey(pk)
	readonlySession(t, sessions, npub)

	render := func(url string) string {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, url, nil)
		req.Header.Set("Accept", "text/html")
		d.ServeIndex(rec, authReq(d, req))
		return rec.Body.String()
	}

	// Unfiltered: the Kinds section appears with both an Images and Documents row.
	all := render("/")
	for _, want := range []string{"Kinds", "Images", "Documents", "sb-kind"} {
		if !strings.Contains(all, want) {
			t.Errorf("all-files view missing %q", want)
		}
	}

	// kind=image: images present, the pdf gone.
	imgs := render("/?kind=image")
	if !strings.Contains(imgs, img1[:12]) || !strings.Contains(imgs, img2[:12]) {
		t.Error("kind=image should list both images")
	}
	if strings.Contains(imgs, pdf[:12]) {
		t.Error("kind=image should not list the pdf")
	}

	// kind=doc: only the pdf.
	docs := render("/?kind=doc")
	if !strings.Contains(docs, pdf[:12]) {
		t.Error("kind=doc should list the pdf")
	}
	if strings.Contains(docs, img1[:12]) || strings.Contains(docs, img2[:12]) {
		t.Error("kind=doc should not list images")
	}

	// A bogus kind is ignored (shows everything).
	bogus := render("/?kind=nope")
	if !strings.Contains(bogus, pdf[:12]) || !strings.Contains(bogus, img1[:12]) {
		t.Error("invalid kind should be ignored, showing all files")
	}
}
