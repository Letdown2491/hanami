package dashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	khatrublossom "github.com/fiatjaf/khatru/blossom"
	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/folders"
	"hanami/internal/library"
	"hanami/internal/privatelist"
	"hanami/internal/privblob"
	"hanami/internal/session"
	"hanami/internal/shares"
)

// folderBundle captures the whole subtree: public + private files under the path
// and its descendants, skips out-of-subtree files, and never treats a private
// ciphertext as a public member.
func TestFolderBundleCapture(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)

	folderList := []folders.Folder{
		{Path: "Docs", Name: "Docs", SHAs: []string{"pub1", "pub2", "prv1"}}, // prv1 is really private
		{Path: "Docs/sub", Name: "sub", SHAs: []string{"pub3"}},
		{Path: "Other", SHAs: []string{"pubX"}},
	}
	lib := library.Library{Items: []library.Item{
		{SHA256: "pub1", Type: "image/png"}, {SHA256: "pub2", Type: "text/plain"},
		{SHA256: "pub3", Type: "application/pdf"}, {SHA256: "pubX", Type: "text/plain"},
	}}
	enc := func(k string) *privatelist.Encryption { return &privatelist.Encryption{Key: k, IV: "iv"} }
	priv := privatelist.PrivateList{Entries: []privatelist.PrivateEntry{
		{SHA256: "prv1", Name: "s1", FolderPath: "Docs", Encryption: enc("k1")},
		{SHA256: "prv2", Name: "s2", FolderPath: "Docs/sub", Encryption: enc("k2")},
		{SHA256: "prvOther", Name: "x", FolderPath: "Other", Encryption: enc("kx")},
	}}

	got := map[string]shares.ShareFile{}
	for _, f := range d.folderBundle(folderList, priv, lib, "Docs") {
		got[f.SHA] = f
	}
	for _, want := range []string{"pub1", "pub2", "pub3", "prv1", "prv2"} {
		if _, ok := got[want]; !ok {
			t.Errorf("bundle missing %q", want)
		}
	}
	for _, no := range []string{"pubX", "prvOther"} {
		if _, ok := got[no]; ok {
			t.Errorf("bundle should not include out-of-subtree %q", no)
		}
	}
	if got["pub1"].Public != true || got["pub1"].Key != "" {
		t.Error("pub1 should be public with no key")
	}
	if got["prv1"].Public != false || got["prv1"].Key != "k1" {
		t.Errorf("prv1 should be private carrying its key, got public=%v key=%q", got["prv1"].Public, got["prv1"].Key)
	}
}

// A folder share serves each file at /s/<id>/f/<sha>/raw: public proxied as-is,
// private decrypted; the landing lists them; revoke turns it all off.
func TestFolderShareServe(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, store := testDash(t, sessions)

	put := func(b []byte) string {
		sum := sha256.Sum256(b)
		sha := hex.EncodeToString(sum[:])
		if err := store.Put(context.Background(),
			khatrublossom.BlobDescriptor{SHA256: sha, Size: len(b), Uploaded: nostr.Now()}, "owner", "", b); err != nil {
			t.Fatal(err)
		}
		return sha
	}
	pubBytes := []byte("public bytes")
	pubSha := put(pubBytes)

	secret := []byte("the secret")
	keyB64, ivB64, ct, err := privblob.Encrypt(secret)
	if err != nil {
		t.Fatal(err)
	}
	privSha := put(ct)

	sh, err := d.shares.Create(shares.Share{
		Owner: "owner", Name: "Docs", Created: time.Now().Unix(),
		Files: []shares.ShareFile{
			{SHA: pubSha, Name: "note.txt", Mime: "text/plain", Public: true},
			{SHA: privSha, Name: "secret.txt", Mime: "text/plain", Key: keyB64, IV: ivB64},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	get := func(p string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		d.ShareRoute(rec, httptest.NewRequest(http.MethodGet, p, nil))
		return rec
	}
	if rec := get("/s/" + sh.ID); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "note.txt") || !strings.Contains(rec.Body.String(), "secret.txt") {
		t.Fatalf("folder landing = %d, want 200 listing both files", rec.Code)
	}
	if rec := get("/s/" + sh.ID + "/f/" + pubSha + "/raw"); rec.Code != http.StatusOK || rec.Body.String() != string(pubBytes) {
		t.Errorf("public file = %d %q, want 200 + plaintext", rec.Code, rec.Body.String())
	}
	if rec := get("/s/" + sh.ID + "/f/" + privSha + "/raw"); rec.Code != http.StatusOK || rec.Body.String() != string(secret) {
		t.Errorf("private file = %d %q, want 200 + decrypted", rec.Code, rec.Body.String())
	}
	if rec := get("/s/" + sh.ID + "/f/deadbeef/raw"); rec.Code != http.StatusNotFound {
		t.Errorf("file not in share = %d, want 404", rec.Code)
	}
	d.shares.Revoke(sh.ID, "owner")
	if rec := get("/s/" + sh.ID + "/f/" + pubSha + "/raw"); rec.Code != http.StatusGone {
		t.Errorf("revoked file = %d, want 410", rec.Code)
	}
}

// folderShareHref respects the per-folder policy: a "none" folder has no Share
// link even when the viewer can write and the master switch is on.
func TestFolderSharePolicyGatesHref(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	shareable := folders.Folder{Path: "Docs", SharePolicy: "all"}
	blocked := folders.Folder{Path: "Docs", SharePolicy: "none"}
	if d.folderShareHref(newFolderPolicy([]folders.Folder{shareable}), shareable, true) == "" {
		t.Error("a shareable folder should have a Share link")
	}
	if got := d.folderShareHref(newFolderPolicy([]folders.Folder{blocked}), blocked, true); got != "" {
		t.Errorf("a policy=none folder must have no Share link, got %q", got)
	}
}

// A non-shareable folder blocks sharing files anywhere in its subtree: the file's
// own folder and every ancestor is checked, and public members are collected too.
func TestFolderPolicyInheritsToFiles(t *testing.T) {
	folderList := []folders.Folder{
		{Path: "Secret", SharePolicy: "none", SHAs: []string{"pubA"}},
		{Path: "Secret/sub", SharePolicy: "all", SHAs: []string{"pubB"}},
		{Path: "Open", SharePolicy: "all", SHAs: []string{"pubC"}},
	}
	if !pathShareBlocked(folderList, "Secret") {
		t.Error("file directly in a none folder should be blocked")
	}
	if !pathShareBlocked(folderList, "Secret/sub") {
		t.Error("file in a subfolder of a none folder should be blocked (inheritance)")
	}
	if pathShareBlocked(folderList, "Open") {
		t.Error("file in a shareable folder should not be blocked")
	}
	if pathShareBlocked(folderList, "") {
		t.Error("a root file should never be blocked")
	}
	bs := blockedShaSet(folderList)
	if !bs["pubA"] || !bs["pubB"] {
		t.Error("public blobs in the blocked subtree should be in the blocked set")
	}
	if bs["pubC"] {
		t.Error("a public blob in a shareable folder must not be blocked")
	}
}

// A folder share must not smuggle out files from a descendant folder marked
// "don't allow sharing" (down-inheritance), and a subfolder of a blocked folder
// is itself blocked (up-inheritance).
func TestFolderBundleRespectsBlockedDescendants(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)

	enc := &privatelist.Encryption{Key: "k", IV: "iv"}
	folderList := []folders.Folder{
		{Path: "Photos", SharePolicy: "all", SHAs: []string{"pubA"}},
		{Path: "Photos/Secret", SharePolicy: "none", SHAs: []string{"pubB"}},
	}
	lib := library.Library{Items: []library.Item{
		{SHA256: "pubA", Type: "image/png"}, {SHA256: "pubB", Type: "image/png"},
	}}
	priv := privatelist.PrivateList{Entries: []privatelist.PrivateEntry{
		{SHA256: "prvA", Name: "a", FolderPath: "Photos", Encryption: enc},
		{SHA256: "prvB", Name: "b", FolderPath: "Photos/Secret", Encryption: enc},
	}}

	got := map[string]bool{}
	for _, f := range d.folderBundle(folderList, priv, lib, "Photos") {
		got[f.SHA] = true
	}
	if !got["pubA"] || !got["prvA"] {
		t.Error("sharing Photos should include its own public + private files")
	}
	if got["pubB"] || got["prvB"] {
		t.Error("sharing Photos must NOT include files from the blocked Photos/Secret subfolder")
	}
	// Up-inheritance: the blocked folder and any descendant of it are blocked.
	if !pathShareBlocked(folderList, "Photos/Secret") {
		t.Error("the none folder itself should be blocked")
	}
	deep := append(folderList, folders.Folder{Path: "Photos/Secret/Trip", SharePolicy: "all"})
	if !pathShareBlocked(deep, "Photos/Secret/Trip") {
		t.Error("a subfolder of a blocked folder should inherit the block")
	}
}
