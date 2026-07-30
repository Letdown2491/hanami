package dashboard

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/blobstore"
	"hanami/internal/blossom"
	"hanami/internal/config"
	"hanami/internal/server"
	"hanami/internal/session"
	"hanami/internal/signer"
)

// hanami's own client against hanami's own wire surface, over HTTP, through the
// REAL middleware stack. Every other client/server round-trip test mounts the
// bare khatru relay, which since 0.13.0 exercises handlers production no longer
// reaches: /upload, /media, /mirror and /list are hanami's. This is the only test
// that proves the pieces still fit together end to end, and it is how peer
// replication and cross-server copy actually talk to a hanami instance.
func TestClientAgainstOwnedWireSurface(t *testing.T) {
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	memberSgn, _ := signer.NewLocal(memberSK)

	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")
	toml := "data_dir = \"" + filepath.ToSlash(dir) + "\"\nservice_url = \"http://local\"\n" +
		"owner_npub = \"" + memberNpub + "\"\nallow_public_reads = true\n"
	if err := os.WriteFile(p, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	store, err := blobstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d := New(cfg, store, sessions, nil)
	relay, bl := server.New(cfg, store)
	// Wrap is what production mounts: hostGuard, csrfGuard, then blossomGuard in
	// front of the relay. Mounting the bare relay here would test khatru instead.
	srv := httptest.NewServer(Wrap(relay, d))
	t.Cleanup(srv.Close)
	bl.ServiceURL = srv.URL

	ctx := context.Background()
	body := []byte("hanami client to hanami wire surface 🌸")
	sha := blossom.SHA256Hex(body)

	// Upload lands in UploadInbound (not khatru's handleUpload) and stores the bytes.
	desc, err := blossom.Upload(ctx, srv.URL, body, "text/plain", memberSgn)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if desc.SHA256 != sha {
		t.Fatalf("descriptor sha = %s, want %s", desc.SHA256, sha)
	}
	if !store.Has(sha) {
		t.Fatal("blob should be on disk after the upload")
	}
	// Proof this really went through UploadInbound rather than falling back to
	// khatru: only hanami's sniffer stores a bare media type (khatru round-tripped
	// it through the extension table, yielding "text/plain; charset=utf-8"), and
	// only hanami's pinned table gives text/plain a ".txt" URL.
	if bd, err := store.Get(ctx, sha); err != nil || bd == nil {
		t.Fatalf("stored descriptor: %v", err)
	} else if bd.Type != "text/plain" {
		t.Errorf("stored type = %q, want a bare text/plain (did khatru answer?)", bd.Type)
	}
	if got := desc.URL[len(desc.URL)-4:]; got != ".txt" {
		t.Errorf("descriptor URL ends %q, want .txt", got)
	}

	// HEAD /<sha> and the BUD-12 list both answer for it.
	if present, _, err := blossom.HasBlob(ctx, srv.URL, sha); err != nil || !present {
		t.Fatalf("HasBlob = %v, %v; want present", present, err)
	}
	blobs, err := blossom.ListServer(ctx, srv.URL, memberPK, memberSgn)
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
		t.Fatalf("blob %s missing from ListInbound's %d entries", sha, len(blobs))
	}

	// Fetch over HTTP with no local store, the healing path a peer uses.
	got, err := blossom.FetchBlob(ctx, nil, []string{srv.URL}, sha, memberSgn)
	if err != nil {
		t.Fatalf("remote fetch: %v", err)
	}
	if string(got) != string(body) {
		t.Fatalf("fetched %q, want %q", got, body)
	}

	// Re-upload of an owned blob is free and must succeed (the quota pre-flight
	// and the enforcer have to agree about dedup, or this 413s).
	if _, err := blossom.Upload(ctx, srv.URL, body, "text/plain", memberSgn); err != nil {
		t.Fatalf("re-upload of an owned blob: %v", err)
	}

	// Delete round-trips and actually removes it.
	if err := blossom.Delete(ctx, srv.URL, sha, memberSgn); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if store.Has(sha) {
		t.Error("blob should be gone after delete")
	}
	if present, _, _ := blossom.HasBlob(ctx, srv.URL, sha); present {
		t.Error("HasBlob should report absent after delete")
	}

	// A stranger's client is refused by the member gate, over the same wire.
	outsiderSgn, _ := signer.NewLocal(nostr.GeneratePrivateKey())
	if _, err := blossom.Upload(ctx, srv.URL, []byte("outsider"), "text/plain", outsiderSgn); err == nil {
		t.Fatal("outsider upload should have been rejected")
	}
}
