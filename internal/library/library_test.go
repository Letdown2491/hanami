package library_test

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	khatrublossom "github.com/fiatjaf/khatru/blossom"
	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/blobstore"
	"hanami/internal/blossom"
	"hanami/internal/config"
	"hanami/internal/library"
	"hanami/internal/server"
	"hanami/internal/signer"
)

// bootServer stands up an in-process hanami Blossom server with the given member
// allowlisted, returning its URL, store, and a cleanup.
func bootServer(t *testing.T, dir, memberNpub string) (string, *blobstore.Store) {
	t.Helper()
	cfgTOML := "data_dir = \"" + filepath.ToSlash(dir) + "\"\nmembers = [\"" + memberNpub + "\"]\nallow_public_reads = true\n"
	cfgPath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfgPath, []byte(cfgTOML), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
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

// Two remote servers plus a local store, proving cross-server dedup, per-blob
// replication tracking, and the local-only case.
func TestLoadMergesAcrossServers(t *testing.T) {
	ctx := context.Background()
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	sgn, _ := signer.NewLocal(memberSK)

	url1, _ := bootServer(t, t.TempDir(), memberNpub)
	url2, _ := bootServer(t, t.TempDir(), memberNpub)
	local, err := blobstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// Blob A on both servers; blob B on server1 only.
	bodyA := []byte("blob A — replicated")
	bodyB := []byte("blob B — server1 only")
	shaA := blossom.SHA256Hex(bodyA)
	shaB := blossom.SHA256Hex(bodyB)
	if _, err := blossom.Upload(ctx, url1, bodyA, "text/plain", sgn); err != nil {
		t.Fatal(err)
	}
	if _, err := blossom.Upload(ctx, url2, bodyA, "text/plain", sgn); err != nil {
		t.Fatal(err)
	}
	if _, err := blossom.Upload(ctx, url1, bodyB, "text/plain", sgn); err != nil {
		t.Fatal(err)
	}

	// Blob C only in the local built-in store.
	bodyC := []byte("blob C — local only")
	shaC := blossom.SHA256Hex(bodyC)
	if err := local.StoreBlob(ctx, shaC, "", bodyC); err != nil {
		t.Fatal(err)
	}
	if err := local.Keep(ctx, mustDescriptor(shaC, len(bodyC)), memberPK); err != nil {
		t.Fatal(err)
	}

	lib := library.Load(ctx, local, []string{url1, url2}, memberPK, sgn)

	okServers := 0
	for _, s := range lib.Servers {
		if s.OK {
			okServers++
		}
	}
	if okServers != 2 {
		t.Errorf("reachable servers = %d, want 2", okServers)
	}
	if lib.TotalBlobs != 3 {
		t.Fatalf("TotalBlobs = %d, want 3 (A,B,C)", lib.TotalBlobs)
	}

	byID := map[string]library.Item{}
	for _, it := range lib.Items {
		byID[it.SHA256] = it
	}

	if a := byID[shaA]; len(a.Servers) != 2 {
		t.Errorf("blob A replication = %d servers, want 2", len(a.Servers))
	}
	if b := byID[shaB]; len(b.Servers) != 1 {
		t.Errorf("blob B replication = %d servers, want 1", len(b.Servers))
	}
	if c, ok := byID[shaC]; !ok || !c.Local || len(c.Servers) != 0 {
		t.Errorf("blob C = %+v, want local-only with no remote servers", c)
	}
}

func mustDescriptor(sha string, size int) khatrublossom.BlobDescriptor {
	return khatrublossom.BlobDescriptor{SHA256: sha, Size: size, Type: "text/plain", Uploaded: nostr.Now()}
}
