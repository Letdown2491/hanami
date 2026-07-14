package dashboard

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/blobstore"
	"hanami/internal/config"
	"hanami/internal/folders"
	"hanami/internal/privatelist"
	"hanami/internal/session"
	"hanami/internal/signer"
)

// encryptGCM produces WebCrypto-compatible AES-256-GCM ciphertext (tag appended).
func encryptGCM(t *testing.T, plain []byte) (ct, key, iv []byte) {
	t.Helper()
	key = make([]byte, 32)
	iv = make([]byte, 12)
	_, _ = rand.Read(key)
	_, _ = rand.Read(iv)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	return gcm.Seal(nil, iv, plain, nil), key, iv
}

func TestPrivateBlobDecryptsAndServesWithRange(t *testing.T) {
	dir := t.TempDir()
	store, err := blobstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{ServiceURL: "http://local", AllowPublicReads: true}

	// Encrypt a payload; its content address is the sha of the ciphertext.
	plain := []byte("private media payload, 0123456789")
	ct, key, iv := encryptGCM(t, plain)
	sum := sha256.Sum256(ct)
	sha := hex.EncodeToString(sum[:])
	ctx := context.Background()
	if err := store.StoreBlob(ctx, sha, "", ct); err != nil {
		t.Fatal(err)
	}

	// Session with a signer + a hydrator exposing the private entry's key/iv.
	sk := nostr.GeneratePrivateKey()
	pk, _ := nostr.GetPublicKey(sk)
	sgn, _ := signer.NewLocal(sk)
	sessions := session.NewManager(func(ctx context.Context, p string) ([]string, []string) { return nil, nil })
	sessions.Adopt(&session.Session{Pubkey: pk, Signer: sgn})

	d := New(cfg, store, sessions, nil).WithHydrator(
		func(ctx context.Context, relays []string, pubkey string, dec privatelist.DecryptFunc, passKey []byte) ([]folders.Folder, privatelist.PrivateList) {
			return nil, privatelist.PrivateList{Entries: []privatelist.PrivateEntry{{
				SHA256: sha,
				Type:   "text/plain",
				Encryption: &privatelist.Encryption{
					Algorithm: "AES-GCM",
					Key:       base64.StdEncoding.EncodeToString(key),
					IV:        base64.StdEncoding.EncodeToString(iv),
				},
			}}}
		})

	// Full fetch → decrypt.
	rec := httptest.NewRecorder()
	d.PrivateBlob(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/app/private-blob?sha="+sha, nil)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Body.String(); got != string(plain) {
		t.Fatalf("decrypted body = %q, want %q", got, plain)
	}

	// Range request → 206 partial content (media seeking).
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/app/private-blob?sha="+sha, nil)
	req.Header.Set("Range", "bytes=0-6")
	d.PrivateBlob(rec, authReq(d, req))
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("range status = %d, want 206", rec.Code)
	}
	if got := rec.Body.String(); got != string(plain[:7]) {
		t.Fatalf("range body = %q, want %q", got, plain[:7])
	}
}

func TestPrivateBlobRequiresSigner(t *testing.T) {
	store, _ := blobstore.Open(t.TempDir())
	cfg := &config.Config{AllowPublicReads: true}
	sessions := session.NewManager(func(ctx context.Context, p string) ([]string, []string) { return nil, nil })
	d := New(cfg, store, sessions, nil)

	// No session → 403.
	rec := httptest.NewRecorder()
	d.PrivateBlob(rec, httptest.NewRequest(http.MethodGet, "/app/private-blob?sha="+
		"1111111111111111111111111111111111111111111111111111111111111111", nil))
	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403 without a signing session", rec.Code)
	}
}
