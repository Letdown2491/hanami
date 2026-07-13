package privblob

import (
	"bytes"
	"encoding/base64"
	"testing"
)

// Encrypt then Decrypt round-trips, and each call uses a fresh key + IV.
func TestEncryptRoundTrip(t *testing.T) {
	plain := []byte("secret sumi-e brushstrokes 🖌️")
	keyB64, ivB64, ct, err := Encrypt(plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(ct, plain) {
		t.Fatal("ciphertext equals plaintext")
	}
	got, err := DecryptB64(keyB64, ivB64, ct)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("round-trip mismatch: %q", got)
	}
	if k, _ := base64.StdEncoding.DecodeString(keyB64); len(k) != 32 {
		t.Errorf("key is %d bytes, want 32", len(k))
	}
	// Fresh randomness per call.
	k2, iv2, _, _ := Encrypt(plain)
	if keyB64 == k2 || ivB64 == iv2 {
		t.Error("key/iv reused across encryptions")
	}
}
