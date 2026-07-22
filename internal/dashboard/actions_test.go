package dashboard

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/blobstore"
	"hanami/internal/blossom"
	"hanami/internal/config"
	"hanami/internal/folders"
	"hanami/internal/imgstrip"
	"hanami/internal/privatelist"
	"hanami/internal/server"
	"hanami/internal/session"
	"hanami/internal/signer"
)

// memberConfig writes + loads a config with one member allowlisted.
func memberConfig(t *testing.T, dir, npub string) *config.Config {
	t.Helper()
	p := filepath.Join(dir, "config.toml")
	toml := "data_dir = \"" + filepath.ToSlash(dir) + "\"\nservice_url = \"http://local\"\n" +
		"owner_npub = \"" + npub + "\"\nmembers = [\"" + npub + "\"]\nallow_public_reads = true\n"
	if err := os.WriteFile(p, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// bootRemote stands up an in-process hanami Blossom server for the member.
func bootRemote(t *testing.T, memberNpub string) (string, *blobstore.Store) {
	t.Helper()
	dir := t.TempDir()
	cfg := memberConfig(t, dir, memberNpub)
	store, err := blobstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	relay, bl := server.New(cfg, store)
	srv := httptest.NewServer(relay)
	t.Cleanup(srv.Close)
	bl.ServiceURL = srv.URL
	return srv.URL, store
}

func multipartFile(t *testing.T, field, filename, ctype string, data []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	hdr := make(map[string][]string)
	hdr["Content-Disposition"] = []string{`form-data; name="` + field + `"; filename="` + filename + `"`}
	hdr["Content-Type"] = []string{ctype}
	pw, err := mw.CreatePart(hdr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = pw.Write(data)
	_ = mw.Close()
	return &buf, mw.FormDataContentType()
}

func TestUploadStoresLocallyAndReplicates(t *testing.T) {
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	sgn, _ := signer.NewLocal(memberSK)

	remoteURL, remoteStore := bootRemote(t, memberNpub)

	// Local built-in store + a member session pointing at the remote server.
	localDir := t.TempDir()
	cfg := memberConfig(t, localDir, memberNpub)
	localStore, _ := blobstore.Open(localDir)
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	sessions.Adopt(&session.Session{Pubkey: memberPK, Signer: sgn, Servers: []string{remoteURL}})
	d := New(cfg, localStore, sessions, nil)

	data := []byte("hanami browser upload payload 🌸")
	sha := blossom.SHA256Hex(data)
	body, ctype := multipartFile(t, "file", "note.txt", "text/plain", data)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/app/upload", body)
	req.Header.Set("Content-Type", ctype)
	d.Upload(rec, authReq(d, req))

	if rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d, want 200 (result page)", rec.Code)
	}
	if !localStore.Has(sha) {
		t.Error("blob should be stored on the built-in server")
	}
	if !remoteStore.Has(sha) {
		t.Error("blob should be replicated to the declared remote server")
	}
	// The result modal reports both targets (server shown by host).
	if body := rec.Body.String(); !strings.Contains(body, "This server") || !strings.Contains(body, hostOf(remoteURL)) {
		t.Error("upload result should list both the local store and the remote server")
	}
}

// A member over their quota is skipped on the built-in store but still replicates
// to their own remote servers (which this instance's quota doesn't govern).
func TestUploadOverQuotaSkipsLocal(t *testing.T) {
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	sgn, _ := signer.NewLocal(memberSK)

	remoteURL, remoteStore := bootRemote(t, memberNpub)

	localDir := t.TempDir()
	cfg := memberConfig(t, localDir, memberNpub)
	if err := cfg.SetMemberQuota(memberPK, 5); err != nil { // 5 bytes: anything real exceeds
		t.Fatal(err)
	}
	localStore, _ := blobstore.Open(localDir)
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	sessions.Adopt(&session.Session{Pubkey: memberPK, Signer: sgn, Servers: []string{remoteURL}})
	d := New(cfg, localStore, sessions, nil)

	data := []byte("this payload is well over five bytes")
	sha := blossom.SHA256Hex(data)
	body, ctype := multipartFile(t, "file", "note.txt", "text/plain", data)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/app/upload", body)
	req.Header.Set("Content-Type", ctype)
	d.Upload(rec, authReq(d, req))

	if rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d, want 200", rec.Code)
	}
	if localStore.Has(sha) {
		t.Error("over-quota upload must not store on the built-in server")
	}
	if !remoteStore.Has(sha) {
		t.Error("the user's own remote server should still receive the blob")
	}
	if b := rec.Body.String(); !strings.Contains(b, "quota exceeded") {
		t.Errorf("result should report the quota rejection; got\n%s", b)
	}
}

// An explicit Name overrides the file's own name in the result (and downstream
// in its drive-node metadata, though that needs a relay to publish).
func TestUploadNameOverride(t *testing.T) {
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	sgn, _ := signer.NewLocal(memberSK)

	localDir := t.TempDir()
	cfg := memberConfig(t, localDir, memberNpub)
	localStore, _ := blobstore.Open(localDir)
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	sessions.Adopt(&session.Session{Pubkey: memberPK, Signer: sgn})
	d := New(cfg, localStore, sessions, nil)

	data := []byte("payload")
	sha := blossom.SHA256Hex(data)
	body, ctype := multipartUpload(t, "orig.txt", "text/plain", data, map[string][]string{
		"name":   {"pretty name.txt"},
		"tsel":   {"1"},
		"target": {localTarget},
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/app/upload", body)
	req.Header.Set("Content-Type", ctype)
	d.Upload(rec, authReq(d, req))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !localStore.Has(sha) {
		t.Error("blob should be stored locally")
	}
	if b := rec.Body.String(); !strings.Contains(b, "pretty name.txt") {
		t.Errorf("result should use the overridden name; got\n%s", b)
	}
	// The result modal refreshes the grid + counts on load so the new file shows.
	if b := rec.Body.String(); !strings.Contains(b, `h-get="/?partial=1"`) || !strings.Contains(b, `h-trigger="load"`) {
		t.Errorf("upload result should carry the grid-refresh trigger; got\n%s", b)
	}
}

// The upload modal renders the file picker, name field, destinations, and the
// public/private choice (for a signer session).
func TestUploadModalRenders(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	signerSession(t, sessions)
	d.WithHydrator(stubFolders())

	rec := httptest.NewRecorder()
	d.UploadModal(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/upload-modal", nil)))
	body := rec.Body.String()
	for _, want := range []string{`type="file"`, `name="name"`, "Store on", "Private", "/app/upload"} {
		if !strings.Contains(body, want) {
			t.Errorf("upload modal missing %q\n%s", want, body)
		}
	}
}

// multipartUpload builds a multipart body with the file plus extra text fields
// (target checkboxes, tsel marker).
func multipartUpload(t *testing.T, filename, ctype string, data []byte, fields map[string][]string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, vs := range fields {
		for _, v := range vs {
			_ = mw.WriteField(k, v)
		}
	}
	hdr := make(map[string][]string)
	hdr["Content-Disposition"] = []string{`form-data; name="file"; filename="` + filename + `"`}
	hdr["Content-Type"] = []string{ctype}
	pw, _ := mw.CreatePart(hdr)
	_, _ = pw.Write(data)
	_ = mw.Close()
	return &buf, mw.FormDataContentType()
}

func TestUploadHonorsTargetSelection(t *testing.T) {
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	sgn, _ := signer.NewLocal(memberSK)

	url1, store1 := bootRemote(t, memberNpub)
	url2, store2 := bootRemote(t, memberNpub)

	localDir := t.TempDir()
	cfg := memberConfig(t, localDir, memberNpub)
	localStore, _ := blobstore.Open(localDir)
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	sessions.Adopt(&session.Session{Pubkey: memberPK, Signer: sgn, Servers: []string{url1, url2}})
	d := New(cfg, localStore, sessions, nil)

	data := []byte("selective replication 🌸")
	sha := blossom.SHA256Hex(data)
	// Choose only url1, not the built-in store, not url2.
	body, ctype := multipartUpload(t, "note.txt", "text/plain", data, map[string][]string{
		"tsel":   {"1"},
		"target": {url1},
	})
	req := httptest.NewRequest(http.MethodPost, "/app/upload", body)
	req.Header.Set("Content-Type", ctype)
	rec := httptest.NewRecorder()
	d.Upload(rec, authReq(d, req))

	if rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d", rec.Code)
	}
	if !store1.Has(sha) {
		t.Error("chosen server1 should have the blob")
	}
	if store2.Has(sha) {
		t.Error("unchosen server2 should NOT have the blob")
	}
	if localStore.Has(sha) {
		t.Error("built-in store was not chosen and should NOT have the blob")
	}
	// The choice is remembered.
	if !strings.Contains(rec.Header().Get("Set-Cookie"), uploadPrefCookie) {
		t.Error("upload should remember the target selection in a cookie")
	}
}

func TestUploadRejectsEmptySelection(t *testing.T) {
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	sgn, _ := signer.NewLocal(memberSK)
	localDir := t.TempDir()
	cfg := memberConfig(t, localDir, memberNpub)
	localStore, _ := blobstore.Open(localDir)
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	sessions.Adopt(&session.Session{Pubkey: memberPK, Signer: sgn, Servers: []string{"http://x"}})
	d := New(cfg, localStore, sessions, nil)

	body, ctype := multipartUpload(t, "n.txt", "text/plain", []byte("x"), map[string][]string{"tsel": {"1"}})
	req := httptest.NewRequest(http.MethodPost, "/app/upload", body)
	req.Header.Set("Content-Type", ctype)
	rec := httptest.NewRecorder()
	d.Upload(rec, authReq(d, req))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("empty selection = %d, want 400", rec.Code)
	}
}

func TestDeleteRemovesEverywhere(t *testing.T) {
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	sgn, _ := signer.NewLocal(memberSK)

	remoteURL, remoteStore := bootRemote(t, memberNpub)
	ctx := context.Background()

	localDir := t.TempDir()
	cfg := memberConfig(t, localDir, memberNpub)
	localStore, _ := blobstore.Open(localDir)

	// Seed a blob on both local + remote.
	data := []byte("to be deleted")
	sha := blossom.SHA256Hex(data)
	_ = localStore.StoreBlob(ctx, sha, "", data)
	if _, err := blossom.Upload(ctx, remoteURL, data, "text/plain", sgn); err != nil {
		t.Fatal(err)
	}
	if !localStore.Has(sha) || !remoteStore.Has(sha) {
		t.Fatal("setup: blob should exist on both stores")
	}

	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	sessions.Adopt(&session.Session{Pubkey: memberPK, Signer: sgn, Servers: []string{remoteURL}})
	d := New(cfg, localStore, sessions, nil)

	// helm request (H-Request) → 200 with out-of-band count fragments; the item
	// row itself is removed by the main swap (h-target=#i-sha).
	req := httptest.NewRequest(http.MethodPost, "/app/delete", bytes.NewBufferString("sha="+sha))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("H-Request", "true")
	rec := httptest.NewRecorder()
	d.Delete(rec, authReq(d, req))

	if rec.Code != http.StatusOK {
		t.Fatalf("helm delete = %d, want 200", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, `id="sealline" h-oob`) {
		t.Errorf("helm delete should emit OOB count fragments, got:\n%s", body)
	}
	if localStore.Has(sha) {
		t.Error("blob should be gone from the built-in store")
	}
	if remoteStore.Has(sha) {
		t.Error("blob should be gone from the remote server")
	}

	// Plain form (no JS) → redirect fallback.
	_ = localStore.StoreBlob(ctx, sha, "", data)
	req2 := httptest.NewRequest(http.MethodPost, "/app/delete", bytes.NewBufferString("sha="+sha))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec2 := httptest.NewRecorder()
	d.Delete(rec2, authReq(d, req2))
	if rec2.Code != http.StatusSeeOther {
		t.Errorf("plain delete = %d, want 303 redirect", rec2.Code)
	}
}

func TestMirrorReplicatesToOtherServer(t *testing.T) {
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	sgn, _ := signer.NewLocal(memberSK)
	ctx := context.Background()

	url1, store1 := bootRemote(t, memberNpub) // has the blob
	url2, store2 := bootRemote(t, memberNpub) // should receive it

	data := []byte("replicate me across servers 🌸")
	sha := blossom.SHA256Hex(data)
	if _, err := blossom.Upload(ctx, url1, data, "text/plain", sgn); err != nil {
		t.Fatal(err)
	}
	if store2.Has(sha) {
		t.Fatal("setup: server2 should not have the blob yet")
	}

	localDir := t.TempDir()
	cfg := memberConfig(t, localDir, memberNpub)
	localStore, _ := blobstore.Open(localDir)
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	sessions.Adopt(&session.Session{Pubkey: memberPK, Signer: sgn, Servers: []string{url1, url2}})
	d := New(cfg, localStore, sessions, nil)
	// Drive-only: Mirror resolves the source servers from the library, which keeps
	// only drive-known blobs. Seed the blob as a loose public file so placementOf
	// finds it (with url1 as its /list server) and the copy has a source to pull from.
	d.WithDrive(driveTreeFromLegacy(
		[]folders.Folder{{Path: "", SHAs: []string{sha}}},
		privatelist.PrivateList{},
	))

	// Copy to the chosen destinations: the built-in store + both servers.
	form := neturl.Values{"sha": {sha}, "target": {localTarget, url1, url2}}
	req := httptest.NewRequest(http.MethodPost, "/app/mirror", bytes.NewBufferString(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	d.Mirror(rec, authReq(d, req))

	if rec.Code != http.StatusOK {
		t.Fatalf("mirror status = %d", rec.Code)
	}
	if !store2.Has(sha) {
		t.Error("server2 should have the blob after mirror (BUD-04 pull)")
	}
	if !store1.Has(sha) {
		t.Error("server1 (source) should still have the blob")
	}
	if !localStore.Has(sha) {
		t.Error("the built-in 'This server' store should also receive the blob")
	}
}

// S3: copying/mirroring a blob into the built-in store also honors the member's
// quota (the funnel is keepLocal, shared with the upload paths).
func TestMirrorToLocalRespectsQuota(t *testing.T) {
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	sgn, _ := signer.NewLocal(memberSK)
	ctx := context.Background()

	srcURL, _ := bootRemote(t, memberNpub) // holds the blob to copy from
	data := []byte("a blob well over the tiny quota we set below")
	sha := blossom.SHA256Hex(data)
	if _, err := blossom.Upload(ctx, srcURL, data, "text/plain", sgn); err != nil {
		t.Fatal(err)
	}

	localDir := t.TempDir()
	cfg := memberConfig(t, localDir, memberNpub)
	if err := cfg.SetMemberQuota(memberPK, 5); err != nil { // 5 bytes: the copy exceeds it
		t.Fatal(err)
	}
	localStore, _ := blobstore.Open(localDir)
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	sessions.Adopt(&session.Session{Pubkey: memberPK, Signer: sgn, Servers: []string{srcURL}})
	d := New(cfg, localStore, sessions, nil)
	// Drive-only: seed the blob as a loose public file so Mirror can resolve srcURL
	// as its source (placement comes from the drive-filtered library).
	d.WithDrive(driveTreeFromLegacy(
		[]folders.Folder{{Path: "", SHAs: []string{sha}}},
		privatelist.PrivateList{},
	))

	form := neturl.Values{"sha": {sha}, "target": {localTarget}}
	req := httptest.NewRequest(http.MethodPost, "/app/mirror", bytes.NewBufferString(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	d.Mirror(rec, authReq(d, req))

	if localStore.Has(sha) {
		t.Error("over-quota copy must not land on the built-in store")
	}
	if b := rec.Body.String(); !strings.Contains(b, "quota exceeded") {
		t.Errorf("mirror result should report the quota rejection; got\n%s", b)
	}
}

// Upload honors the ingest cap: with the only slot held and the request context
// canceled, the handler backs out without storing anything.
func TestUploadRespectsIngestCap(t *testing.T) {
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	sgn, _ := signer.NewLocal(memberSK)

	localDir := t.TempDir()
	cfg := memberConfig(t, localDir, memberNpub)
	localStore, _ := blobstore.Open(localDir)
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	sessions.Adopt(&session.Session{Pubkey: memberPK, Signer: sgn})
	d := New(cfg, localStore, sessions, nil)

	// Saturate a cap-1 limiter, then upload with an already-canceled context.
	d.ingest = newIngestLimiter(1)
	if !d.ingest.acquire(context.Background()) {
		t.Fatal("setup: should hold the only slot")
	}

	data := []byte("blocked by the ingest cap")
	sha := blossom.SHA256Hex(data)
	body, ctype := multipartFile(t, "file", "n.txt", "text/plain", data)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodPost, "/app/upload", body).WithContext(ctx)
	req.Header.Set("Content-Type", ctype)
	rec := httptest.NewRecorder()
	d.Upload(rec, authReq(d, req))

	if localStore.Has(sha) {
		t.Error("upload must not store while the ingest cap is saturated and ctx is canceled")
	}
}

func TestUploadRequiresSession(t *testing.T) {
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions) // no session adopted
	req := httptest.NewRequest(http.MethodPost, "/app/upload", nil)
	rec := httptest.NewRecorder()
	d.Upload(rec, authReq(d, req))
	if rec.Code != http.StatusForbidden {
		t.Errorf("upload without session = %d, want 403", rec.Code)
	}
}

func TestUploadStripsExifByDefault(t *testing.T) {
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	sgn, _ := signer.NewLocal(memberSK)

	localDir := t.TempDir()
	cfg := memberConfig(t, localDir, memberNpub)
	localStore, _ := blobstore.Open(localDir)
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	sessions.Adopt(&session.Session{Pubkey: memberPK, Signer: sgn})
	d := New(cfg, localStore, sessions, nil)

	// A JPEG carrying an EXIF (APP1) segment with a "secret" GPS string + a scan.
	seg := func(m byte, p []byte) []byte {
		n := len(p) + 2
		return append([]byte{0xFF, m, byte(n >> 8), byte(n)}, p...)
	}
	jpeg := []byte{0xFF, 0xD8}
	jpeg = append(jpeg, seg(0xE1, append([]byte("Exif\x00\x00"), []byte("GPS secret-location")...))...)
	jpeg = append(jpeg, seg(0xDB, []byte{0, 1, 2, 3})...)
	jpeg = append(jpeg, 0xFF, 0xDA, 0x00, 0x04, 0x11, 0x22, 0xFF, 0xD9)

	origSha := blossom.SHA256Hex(jpeg)
	cleanSha := blossom.SHA256Hex(imgstrip.StripJPEG(jpeg))
	if origSha == cleanSha {
		t.Fatal("test setup: stripping should change the bytes")
	}

	body, ctype := multipartFile(t, "file", "photo.jpg", "image/jpeg", jpeg)
	req := httptest.NewRequest(http.MethodPost, "/app/upload", body)
	req.Header.Set("Content-Type", ctype)
	rec := httptest.NewRecorder()
	d.Upload(rec, authReq(d, req))

	if !localStore.Has(cleanSha) {
		t.Error("the stored blob should be the stripped (clean) image")
	}
	if localStore.Has(origSha) {
		t.Error("the original EXIF-bearing image should NOT be stored")
	}
	if !strings.Contains(rec.Body.String(), "stripped") {
		t.Error("the result should report metadata was stripped")
	}
}
