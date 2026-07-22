// Package privatelist handles Bloom's encrypted private library: a kind-30000
// list with d="private" whose content is either NIP-44 self-encrypted (handled
// by the signer) or passphrase-locked with an AES-256-GCM envelope. New lists are
// written with a v3 envelope (Argon2id, memory-hard); a legacy v2 envelope
// (PBKDF2-SHA256) is still read for compatibility but never written. This file
// holds the passphrase envelope crypto (the payload parser lives in parse.go),
// ported from src/nostr/privateList.ts; it must stay byte-compatible with
// existing lists on relays, so the golden vector in the test is Node-produced.
package privatelist

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	passphraseKDF = "PBKDF2-SHA256" // v2 envelope (Bloom legacy; readable, not written)
	argon2KDF     = "Argon2id"      // v3 envelope (hanami; memory-hard, written for new lists)

	// Argon2id parameters for v3. 64 MiB / 3 passes / 4 lanes is comfortably above
	// OWASP's interactive floor and memory-hard, so a leaked (public-relay) list
	// resists GPU/ASIC brute-force far better than PBKDF2.
	argon2Mem    = 64 * 1024 // KiB
	argon2Time   = 3
	argon2Lanes  = 4
	argon2KeyLen = 32
)

// Envelope is the on-disk shape of a passphrase-locked private list content. v2
// (Bloom) uses PBKDF2 with Iter; v3 (hanami) uses Argon2id with Mem/Time/Lanes.
type Envelope struct {
	V     int    `json:"v"`
	KDF   string `json:"kdf"`
	Iter  int    `json:"iter,omitempty"`  // v2 (PBKDF2)
	Mem   int    `json:"mem,omitempty"`   // v3 (Argon2id) memory in KiB
	Time  int    `json:"time,omitempty"`  // v3 passes
	Lanes int    `json:"lanes,omitempty"` // v3 parallelism
	Salt  string `json:"salt"`            // base64
	IV    string `json:"iv"`              // base64
	Data  string `json:"data"`            // base64 (ciphertext‖GCM tag)
}

// IsPassphraseEnvelope reports whether content is a passphrase envelope, v2
// PBKDF2 (Bloom) or v3 Argon2id (hanami), as opposed to NIP-44 self-encrypted
// content, which the signer decrypts.
func IsPassphraseEnvelope(content string) bool {
	if !strings.HasPrefix(strings.TrimLeft(content, " \t\r\n"), "{") {
		return false
	}
	var e Envelope
	if json.Unmarshal([]byte(content), &e) != nil {
		return false
	}
	if e.Data == "" {
		return false
	}
	return (e.V == 2 && e.KDF == passphraseKDF) || (e.V == 3 && e.KDF == argon2KDF)
}

// deriveEnvelopeKey derives the AES-256 key for an envelope, dispatching on its
// KDF version.
func deriveEnvelopeKey(env Envelope, passphrase string, salt []byte) ([]byte, error) {
	switch {
	case env.V == 3 && env.KDF == argon2KDF:
		// Bound the cost parameters read from the (JSON) envelope so a corrupt or
		// hostile one can't request, e.g., 4 GiB and OOM the daemon. hanami's own
		// v3 params (64 MiB / 3 / 4) sit well inside these limits.
		if env.Mem < 8*1024 || env.Mem > 1<<20 || env.Time < 1 || env.Time > 16 || env.Lanes < 1 || env.Lanes > 16 {
			return nil, fmt.Errorf("privatelist: argon2 params out of range (mem=%d time=%d lanes=%d)", env.Mem, env.Time, env.Lanes)
		}
		return argon2.IDKey([]byte(passphrase), salt, uint32(env.Time), uint32(env.Mem), uint8(env.Lanes), argon2KeyLen), nil
	case env.V == 2 && env.KDF == passphraseKDF:
		// Cap the iteration count read from the (JSON) envelope so a corrupt or huge
		// value can't stall unlock (CPU DoS); reject a non-positive one. No lower
		// floor: legacy Bloom lists may legitimately use fewer iterations than the
		// current OWASP recommendation, and rejecting them would lock the owner out
		// of their own data. Not attacker-reachable anyway (the list is owner-signed).
		if env.Iter <= 0 || env.Iter > 10_000_000 {
			return nil, fmt.Errorf("privatelist: pbkdf2 iterations out of range (%d)", env.Iter)
		}
		return DeriveKey(passphrase, salt, env.Iter)
	default:
		return nil, fmt.Errorf("privatelist: unsupported envelope v%d kdf %q", env.V, env.KDF)
	}
}

// ResealEnvelope re-encrypts plaintext under an already-derived key, preserving
// the source envelope's KDF version, parameters, and salt, only the IV and data
// change. This is how a passphrase-locked list is rewritten without re-deriving
// from the passphrase, and it fixes the prior bug where a v3 (Argon2id) list was
// silently rewritten as v2 PBKDF2 with iter=0 (an unrecoverable lockout).
func ResealEnvelope(env Envelope, plaintext string, key []byte) (string, error) {
	iv := make([]byte, 12)
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	ct := gcm.Seal(nil, iv, []byte(plaintext), nil)
	env.IV = base64.StdEncoding.EncodeToString(iv)
	env.Data = base64.StdEncoding.EncodeToString(ct)
	b, err := json.Marshal(env)
	return string(b), err
}

// EncryptEnvelopeV3 seals a plaintext payload under an Argon2id-derived key,
// producing a fresh v3 envelope. This is what hanami writes for new
// passphrase-locked lists, memory-hard, unlike the v2 PBKDF2 it can still read.
func EncryptEnvelopeV3(plaintext, passphrase string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(passphrase), salt, argon2Time, argon2Mem, argon2Lanes, argon2KeyLen)
	iv := make([]byte, 12)
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	ct := gcm.Seal(nil, iv, []byte(plaintext), nil)
	b, err := json.Marshal(Envelope{
		V: 3, KDF: argon2KDF, Mem: argon2Mem, Time: argon2Time, Lanes: argon2Lanes,
		Salt: base64.StdEncoding.EncodeToString(salt),
		IV:   base64.StdEncoding.EncodeToString(iv),
		Data: base64.StdEncoding.EncodeToString(ct),
	})
	return string(b), err
}

// DeriveKey derives the AES-256 key from a passphrase via PBKDF2-SHA256.
func DeriveKey(passphrase string, salt []byte, iter int) ([]byte, error) {
	return pbkdf2.Key(sha256.New, passphrase, salt, iter, 32)
}

// ParseEnvelope decodes the JSON envelope and its salt.
func ParseEnvelope(content string) (Envelope, []byte, error) {
	var e Envelope
	if err := json.Unmarshal([]byte(content), &e); err != nil {
		return Envelope{}, nil, err
	}
	salt, err := base64.StdEncoding.DecodeString(e.Salt)
	if err != nil {
		return Envelope{}, nil, fmt.Errorf("privatelist: bad salt base64: %w", err)
	}
	return e, salt, nil
}

// DecryptEnvelope decrypts a passphrase envelope's content with a derived key,
// returning the plaintext JSON payload.
func DecryptEnvelope(content string, key []byte) (string, error) {
	var e Envelope
	if err := json.Unmarshal([]byte(content), &e); err != nil {
		return "", err
	}
	iv, err := base64.StdEncoding.DecodeString(e.IV)
	if err != nil {
		return "", fmt.Errorf("privatelist: bad iv base64: %w", err)
	}
	data, err := base64.StdEncoding.DecodeString(e.Data)
	if err != nil {
		return "", fmt.Errorf("privatelist: bad data base64: %w", err)
	}
	// Pin the standard 12-byte GCM nonce (writes always use 12); rejecting an off-size
	// nonce from the envelope keeps decrypt from honoring a shorter, weaker nonce chosen
	// by whoever produced the (owner-signed) list.
	if len(iv) != 12 {
		return "", fmt.Errorf("privatelist: nonce must be 12 bytes, got %d", len(iv))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	plain, err := gcm.Open(nil, iv, data, nil)
	if err != nil {
		return "", fmt.Errorf("privatelist: decrypt failed (wrong passphrase or corrupt list): %w", err)
	}
	return string(plain), nil
}

// EncryptEnvelope re-encrypts a plaintext payload under the passphrase key,
// producing a fresh v2 envelope with a random 12-byte IV (matching the TS,
// which regenerates the IV on every write).
func EncryptEnvelope(plaintext string, key, salt []byte, iter int) (string, error) {
	iv := make([]byte, 12)
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	ct := gcm.Seal(nil, iv, []byte(plaintext), nil)
	b, err := json.Marshal(Envelope{
		V:    2,
		KDF:  passphraseKDF,
		Iter: iter,
		Salt: base64.StdEncoding.EncodeToString(salt),
		IV:   base64.StdEncoding.EncodeToString(iv),
		Data: base64.StdEncoding.EncodeToString(ct),
	})
	return string(b), err
}
