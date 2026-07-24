package drive

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip44"
)

// NodeKind is the encrypted drive-node event kind (parameterized-replaceable):
// one event per node, file or folder. A play on NIP-94 File Metadata (kind 1063)
// lifted into the 30000-39999 range, since the drive is an encrypted file-metadata
// index. Provisional; to be reserved via a nostr PR. See docs/drive.md.
const NodeKind = 30630

// Root is the parent sentinel for a top-level node.
const Root = "root"

// NodeType distinguishes a file node from a folder node. It lives in the encrypted
// content, never a cleartext tag, so relays cannot tell files from folders.
type NodeType string

const (
	TypeFile   NodeType = "file"
	TypeFolder NodeType = "folder"
)

// Node is the decrypted content of a drive node. Fields irrelevant to the node's
// type are omitted (see docs/drive.md).
type Node struct {
	Type    NodeType `json:"type"`
	Name    string   `json:"name"`
	Parent  string   `json:"parent"`            // parent folder id, or Root
	Deleted bool     `json:"deleted,omitempty"` // tombstone: this node's event replaces the real one so the deletion survives even where NIP-09 isn't honored

	// File fields.
	BlobHash   string   `json:"blobHash,omitempty"`
	Size       int64    `json:"size,omitempty"`
	MIME       string   `json:"mime,omitempty"`
	Public     bool     `json:"public,omitempty"`
	BlobKey    string   `json:"blobKey,omitempty"`   // base64 AES-256 key; private files only
	Encv       int      `json:"encv,omitempty"`      // private-blob encryption-format version (1 = segmented AEAD); absent/1 for new files
	BlobNonce  string   `json:"blobNonce,omitempty"` // LEGACY: base64 12-byte nonce for the old whole-file GCM format; present only on pre-segmented / Bloom-migrated private files, read-only. New segmented files omit it (nonces are derived).
	Servers    []string `json:"servers,omitempty"`   // server hints that hold the blob (so a private blob is findable even if the server left your list)
	UploadedAt int64    `json:"uploadedAt,omitempty"`
	PlainSHA   string   `json:"ox,omitempty"`  // NIP-94 ox: plaintext hash, for integrity + dedup (private files; != BlobHash)
	Dim        string   `json:"dim,omitempty"` // image dimensions "WxH"
	Alt        string   `json:"alt,omitempty"` // accessibility text

	// Folder fields.
	Color       string `json:"color,omitempty"`
	Emoji       string `json:"emoji,omitempty"`
	SharePolicy string `json:"sharePolicy,omitempty"`
}

// NewID returns a random 16-hex-char node id (used as the event's d tag).
func NewID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("drive: new id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// NodeEvent builds the unsigned kind:30630 event for a node: d = id, content = the
// node JSON encrypted under dk (NIP-44 with dk as the conversation key). The caller
// signs and publishes it.
func NodeEvent(id string, n Node, dk [KeyLen]byte) (nostr.Event, error) {
	raw, err := json.Marshal(n)
	if err != nil {
		return nostr.Event{}, fmt.Errorf("drive: marshal node: %w", err)
	}
	ct, err := nip44.Encrypt(string(raw), dk)
	if err != nil {
		return nostr.Event{}, fmt.Errorf("drive: encrypt node: %w", err)
	}
	return nostr.Event{
		Kind:    NodeKind,
		Tags:    nostr.Tags{{"d", id}, {"client", "hanami"}},
		Content: ct,
	}, nil
}

// ParseNode reads a node event: its id (d tag) and its decrypted content.
func ParseNode(ev *nostr.Event, dk [KeyLen]byte) (string, Node, error) {
	if ev == nil {
		return "", Node{}, fmt.Errorf("drive: nil event")
	}
	pt, err := nip44.Decrypt(ev.Content, dk)
	if err != nil {
		return "", Node{}, fmt.Errorf("drive: decrypt node: %w", err)
	}
	var n Node
	if err := json.Unmarshal([]byte(pt), &n); err != nil {
		return "", Node{}, fmt.Errorf("drive: unmarshal node: %w", err)
	}
	return ev.Tags.GetD(), n, nil
}
