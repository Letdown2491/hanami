// Package drive implements hanami's encrypted drive: a private file system whose
// index (files and folders) lives as encrypted nodes on Nostr relays (kind 30630)
// and whose blobs live on Blossom. See docs/drive.md.
//
// This file covers the drive key (DK): a random 32-byte secret used directly as
// the NIP-44 conversation key for every node's content. DK is unlocked once per
// session (one signer decrypt of its wrapped form, stored via the appdata layer
// under d="hanami/drive-key") and then encrypts/decrypts all node content locally,
// with no further signer round-trips.
package drive

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

// KeyLen is the drive key size: a NIP-44 conversation key ([32]byte) used directly.
const KeyLen = 32

// NewKey generates a random drive key.
func NewKey() ([KeyLen]byte, error) {
	var k [KeyLen]byte
	if _, err := rand.Read(k[:]); err != nil {
		return k, fmt.Errorf("drive: generate key: %w", err)
	}
	return k, nil
}

// KeyDoc is the stored (pre-encryption) form of the drive key: hex in a tiny JSON
// object that the appdata store encrypts NIP-44-to-self under d="hanami/drive-key".
type KeyDoc struct {
	K string `json:"k"`
}

// Wrap turns a drive key into its storable doc.
func Wrap(k [KeyLen]byte) KeyDoc { return KeyDoc{K: hex.EncodeToString(k[:])} }

// Decode parses a stored drive-key doc back into the key, validating its length.
func (d KeyDoc) Decode() ([KeyLen]byte, error) {
	var k [KeyLen]byte
	b, err := hex.DecodeString(d.K)
	if err != nil {
		return k, fmt.Errorf("drive: decode key: %w", err)
	}
	if len(b) != KeyLen {
		return k, fmt.Errorf("drive: key must be %d bytes, got %d", KeyLen, len(b))
	}
	copy(k[:], b)
	return k, nil
}
