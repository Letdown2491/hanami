package blossom_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/blobstore"
	"hanami/internal/blossom"
	"hanami/internal/config"
	"hanami/internal/server"
	"hanami/internal/signer"
)

// Full Go client ↔ Go server loop, entirely in-process: boot the real hanami
// Blossom server over httptest, then drive it with the Go client. Proves the
// allowlist gate, upload/list/fetch, and the local-store fast-path, offline and
// deterministic.
func TestClientServerRoundTrip(t *testing.T) {
	dir := t.TempDir()

	// Member + outsider keys.
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	outsiderSK := nostr.GeneratePrivateKey()

	// Config with the member allowlisted (written + loaded via the real path).
	cfgTOML := "listen_addr = \"127.0.0.1:0\"\ndata_dir = \"" + filepath.ToSlash(dir) +
		"\"\nmembers = [\"" + memberNpub + "\"]\nallow_public_reads = true\n"
	cfgPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte(cfgTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config: %v", err)
	}

	store, err := blobstore.Open(dir)
	if err != nil {
		t.Fatalf("blobstore: %v", err)
	}

	relay, bl := server.New(cfg, store)
	srv := httptest.NewServer(relay)
	defer srv.Close()
	bl.ServiceURL = srv.URL // now that the listen addr is known

	memberSigner, _ := signer.NewLocal(memberSK)
	outsiderSigner, _ := signer.NewLocal(outsiderSK)
	ctx := context.Background()
	body := []byte("hanami go client↔server roundtrip 🌸")
	sha := blossom.SHA256Hex(body)

	// 1) Member upload.
	d, err := blossom.Upload(ctx, srv.URL, body, "text/plain", memberSigner)
	if err != nil {
		t.Fatalf("member upload: %v", err)
	}
	if d.SHA256 != sha {
		t.Fatalf("descriptor sha = %s, want %s", d.SHA256, sha)
	}

	// 2) Fetch via the LOCAL fast-path (store holds the bytes → no HTTP).
	got, err := blossom.FetchBlob(ctx, store, nil, sha)
	if err != nil {
		t.Fatalf("local fetch: %v", err)
	}
	if string(got) != string(body) {
		t.Fatalf("local fetch mismatch: got %q", got)
	}

	// 3) Fetch over HTTP with no local store (healing path).
	got2, err := blossom.FetchBlob(ctx, nil, []string{srv.URL}, sha)
	if err != nil {
		t.Fatalf("remote fetch: %v", err)
	}
	if string(got2) != string(body) {
		t.Fatalf("remote fetch mismatch: got %q", got2)
	}

	// 4) Member list shows the blob.
	blobs, err := blossom.ListServer(ctx, srv.URL, memberPK, memberSigner)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	found := false
	for _, b := range blobs {
		if b.SHA256 == sha {
			found = true
		}
	}
	if !found {
		t.Fatalf("blob %s not in list (%d entries)", sha, len(blobs))
	}

	// 5) Outsider upload is rejected by the allowlist gate.
	if _, err := blossom.Upload(ctx, srv.URL, []byte("outsider"), "text/plain", outsiderSigner); err == nil {
		t.Fatal("outsider upload should have been rejected")
	}

	// 6) Member delete removes it.
	if err := blossom.Delete(ctx, srv.URL, sha, memberSigner); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if store.Has(sha) {
		t.Fatal("blob bytes should be gone after delete")
	}
}

// The wire path enforces a member's storage quota: an upload that would exceed it
// is rejected, and lifting the quota lets the same upload through.
func TestUploadQuotaEnforced(t *testing.T) {
	dir := t.TempDir()
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)

	cfgTOML := "listen_addr = \"127.0.0.1:0\"\ndata_dir = \"" + filepath.ToSlash(dir) +
		"\"\nmembers = [\"" + memberNpub + "\"]\n"
	cfgPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte(cfgTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	store, err := blobstore.Open(dir)
	if err != nil {
		t.Fatalf("blobstore: %v", err)
	}

	relay, bl := server.New(cfg, store)
	srv := httptest.NewServer(relay)
	defer srv.Close()
	bl.ServiceURL = srv.URL

	memberSigner, _ := signer.NewLocal(memberSK)
	ctx := context.Background()
	body := []byte("fifty-ish bytes of blob content for the quota test!!")

	// Quota smaller than the blob: rejected.
	if err := cfg.SetMemberQuota(memberPK, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := blossom.Upload(ctx, srv.URL, body, "text/plain", memberSigner); err == nil {
		t.Fatal("upload over quota should be rejected")
	}
	if store.Has(blossom.SHA256Hex(body)) {
		t.Fatal("a rejected upload must not store bytes")
	}

	// Lift the quota: the same upload succeeds.
	if err := cfg.SetMemberQuota(memberPK, 1<<20); err != nil {
		t.Fatal(err)
	}
	if _, err := blossom.Upload(ctx, srv.URL, body, "text/plain", memberSigner); err != nil {
		t.Fatalf("upload within quota should succeed: %v", err)
	}
}

// A forged "x" tag can't buy dedup credit to bypass the quota: the upload hook
// runs before the body is hashed, so it grants no credit and counts honest size.
func TestUploadQuotaForgedXTag(t *testing.T) {
	dir := t.TempDir()
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)

	cfgTOML := "listen_addr = \"127.0.0.1:0\"\ndata_dir = \"" + filepath.ToSlash(dir) +
		"\"\nmembers = [\"" + memberNpub + "\"]\n"
	cfgPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte(cfgTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	store, err := blobstore.Open(dir)
	if err != nil {
		t.Fatalf("blobstore: %v", err)
	}
	relay, bl := server.New(cfg, store)
	srv := httptest.NewServer(relay)
	defer srv.Close()
	bl.ServiceURL = srv.URL

	memberSigner, _ := signer.NewLocal(memberSK)
	ctx := context.Background()

	// Own one small blob, then pin the quota exactly at current usage.
	small := []byte("small owned blob")
	shaSmall := blossom.SHA256Hex(small)
	if _, err := blossom.Upload(ctx, srv.URL, small, "text/plain", memberSigner); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetMemberQuota(memberPK, int64(len(small))); err != nil {
		t.Fatal(err)
	}

	// Forge an upload of a DIFFERENT, larger body while claiming x = the owned sha.
	big := []byte("a much larger body that should be rejected by the quota guard!!")
	authHdr, err := blossom.AuthHeader(ctx, memberSigner, "upload", srv.URL, shaSmall)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPut, srv.URL+"/upload", bytes.NewReader(big))
	req.Header.Set("Authorization", authHdr)
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Content-Length", strconv.Itoa(len(big)))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated {
		t.Fatalf("forged-x upload should be rejected, got %d", resp.StatusCode)
	}
	if store.Has(blossom.SHA256Hex(big)) {
		t.Error("forged-x over-quota blob must not be stored")
	}
}

// The wire /list endpoint is isolated: a member enumerates only their own blobs,
// never another member's (reads-by-hash stay public, enumeration does not).
func TestListIsolation(t *testing.T) {
	dir := t.TempDir()
	aSK := nostr.GeneratePrivateKey()
	aPK, _ := nostr.GetPublicKey(aSK)
	aNpub, _ := nip19.EncodePublicKey(aPK)
	bSK := nostr.GeneratePrivateKey()
	bPK, _ := nostr.GetPublicKey(bSK)
	bNpub, _ := nip19.EncodePublicKey(bPK)

	cfgTOML := "listen_addr = \"127.0.0.1:0\"\ndata_dir = \"" + filepath.ToSlash(dir) +
		"\"\nmembers = [\"" + aNpub + "\", \"" + bNpub + "\"]\n"
	cfgPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte(cfgTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	store, err := blobstore.Open(dir)
	if err != nil {
		t.Fatalf("blobstore: %v", err)
	}
	relay, bl := server.New(cfg, store)
	srv := httptest.NewServer(relay)
	defer srv.Close()
	bl.ServiceURL = srv.URL

	aSigner, _ := signer.NewLocal(aSK)
	bSigner, _ := signer.NewLocal(bSK)
	ctx := context.Background()

	if _, err := blossom.Upload(ctx, srv.URL, []byte("a's blob"), "text/plain", aSigner); err != nil {
		t.Fatal(err)
	}
	// A lists their own: allowed.
	if _, err := blossom.ListServer(ctx, srv.URL, aPK, aSigner); err != nil {
		t.Errorf("member should list their own blobs: %v", err)
	}
	// B tries to enumerate A's blobs: rejected.
	if _, err := blossom.ListServer(ctx, srv.URL, aPK, bSigner); err == nil {
		t.Error("a member must not be able to list another member's blobs")
	}
	// B lists their own (empty): allowed.
	if _, err := blossom.ListServer(ctx, srv.URL, bPK, bSigner); err != nil {
		t.Errorf("member should list their own (empty) blobs: %v", err)
	}
}
