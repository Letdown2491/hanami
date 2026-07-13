package privblob

import (
	"encoding/base64"
	"testing"
)

// Golden vector produced by Node's WebCrypto (subtle.encrypt, AES-256-GCM) —
// the exact code path that encrypted existing users' private blobs in the
// TypeScript daemon. Decrypting it here proves the Go port is byte-for-byte
// interoperable with data already on users' Blossom servers. Mirrors
// test/privateBlob.test.ts.
const (
	goldenKeyB64    = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
	goldenIVB64     = "oKGio6Slpqeoqaqr"
	goldenCipherB64 = "jn0QQSrnIs8QDPGycx/gqR/eNXSyVcL4vOixI5k32el46GcPMK7rjDKFWwjGCadnhqj9nKZwtw=="
	goldenPlaintext = "hello, private world — 日本語 🌸"
)

func TestDecryptGoldenVector(t *testing.T) {
	ct, err := base64.StdEncoding.DecodeString(goldenCipherB64)
	if err != nil {
		t.Fatalf("decode ciphertext: %v", err)
	}
	got, err := DecryptB64(goldenKeyB64, goldenIVB64, ct)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if string(got) != goldenPlaintext {
		t.Fatalf("plaintext mismatch:\n got %q\nwant %q", got, goldenPlaintext)
	}
}

// GCM integrity: a wrong key must be rejected by the tag check, not silently
// return garbage. Mirrors the "wrong key is rejected" case in the TS test.
func TestDecryptWrongKeyRejected(t *testing.T) {
	ct, err := base64.StdEncoding.DecodeString(goldenCipherB64)
	if err != nil {
		t.Fatalf("decode ciphertext: %v", err)
	}
	wrongKey := base64.StdEncoding.EncodeToString(make([]byte, 32)) // all-zero, != golden
	if _, err := DecryptB64(wrongKey, goldenIVB64, ct); err == nil {
		t.Fatal("expected decryption with wrong key to fail, but it succeeded")
	}
}
