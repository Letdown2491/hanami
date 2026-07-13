// Package privblob decrypts Bloom-format private blobs: AES-256-GCM with a
// random 32-byte key and 12-byte IV (both stored base64 in the NIP-51 private
// list). The ciphertext is WebCrypto's subtle.encrypt output — the raw
// ciphertext with the 16-byte GCM tag appended — which is exactly the layout
// crypto/cipher's AEAD.Open expects. So blobs encrypted by the TypeScript
// daemon decrypt here unchanged; this is the interop-critical seam of the
// Go migration. See internal/privblob/privblob_test.go for the golden vector.
package privblob

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"fmt"
)

// Encrypt seals plaintext with a fresh random AES-256 key and 12-byte GCM nonce,
// producing ciphertext in the same layout Decrypt (and WebCrypto) expect: the
// raw ciphertext with the 16-byte GCM tag appended. Returns the key and IV
// (base64) to record in the private list, plus the ciphertext to store as the
// content-addressed blob. Each file gets its own key — no reuse.
func Encrypt(plaintext []byte) (keyB64, ivB64 string, ciphertext []byte, err error) {
	key := make([]byte, 32)
	if _, err = rand.Read(key); err != nil {
		return "", "", nil, err
	}
	iv := make([]byte, 12)
	if _, err = rand.Read(iv); err != nil {
		return "", "", nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", "", nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", "", nil, err
	}
	ciphertext = gcm.Seal(nil, iv, plaintext, nil)
	return base64.StdEncoding.EncodeToString(key), base64.StdEncoding.EncodeToString(iv), ciphertext, nil
}

// Decrypt returns the plaintext of an AES-256-GCM ciphertext. key must be 32
// bytes; iv is Bloom's 12-byte nonce. ciphertext is the encrypted bytes with
// the GCM tag appended, as produced by WebCrypto's subtle.encrypt.
func Decrypt(key, iv, ciphertext []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("privblob: key is %d bytes, want 32", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	// NonceSize follows the recorded IV (Bloom uses 12; WithNonceSize keeps us
	// robust if an older entry differs). Tag length is GCM's default 16 bytes,
	// matching WebCrypto.
	gcm, err := cipher.NewGCMWithNonceSize(block, len(iv))
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, iv, ciphertext, nil)
	if err != nil {
		return nil, fmt.Errorf("privblob: decrypt failed (bad key/iv or corrupt blob): %w", err)
	}
	return plain, nil
}

// DecryptB64 is Decrypt with base64-encoded key and iv, matching how the
// per-file encryption keys are stored in the private list.
func DecryptB64(keyB64, ivB64 string, ciphertext []byte) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(keyB64)
	if err != nil {
		return nil, fmt.Errorf("privblob: bad key base64: %w", err)
	}
	iv, err := base64.StdEncoding.DecodeString(ivB64)
	if err != nil {
		return nil, fmt.Errorf("privblob: bad iv base64: %w", err)
	}
	return Decrypt(key, iv, ciphertext)
}
