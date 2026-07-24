package privatelist

import (
	"encoding/json"
	"strings"
)

// Encryption is the per-file AES-GCM key material recorded in a private entry.
type Encryption struct {
	Algorithm string
	Key       string // base64
	IV        string // base64
}

// PrivateEntry is one file in the decrypted private library.
type PrivateEntry struct {
	SHA256     string
	Name       string
	Type       string
	Size       *int64
	FolderPath string
	Encryption *Encryption
	Servers    []string
	// NIP-94 file metadata carried on the drive node. PlainSHA is `ox`, the
	// plaintext hash, distinct from SHA256 (the ciphertext hash) for private
	// files; Dim is `WxH` for images; Alt is accessibility text. Not persisted in
	// the legacy Bloom list.
	PlainSHA string
	Dim      string
	Alt      string
}

// FileMeta is decoded public metadata for a blob (name, type, size, placement,
// and NIP-94 dim/alt), keyed by its sha256. It is the public counterpart to
// PrivateEntry (no key material) and is produced from the drive tree; a nil/zero
// value means "no metadata known for this blob."
type FileMeta struct {
	SHA256     string
	Name       string
	Type       string
	Size       *int64
	Dim        string
	Alt        string
	Servers    []string
	UploadedAt int64 // per-owner upload time from the drive node, so a co-owner of the same bytes can't shift it via the shared blob row
}

// PrivateList is the decrypted (or locked) private library.
type PrivateList struct {
	Locked  bool
	Entries []PrivateEntry
}

// rawEnc / rawMeta / rawEntry mirror the on-wire JSON shape of a private-list
// entry. Named (not anonymous) so the serializer can reconstruct them.
type rawEnc struct {
	Algorithm string `json:"algorithm"`
	Key       string `json:"key"`
	IV        string `json:"iv"`
}

type rawMeta struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Size       *int64 `json:"size,omitempty"`
	FolderPath string `json:"folderPath"`
}

type rawEntry struct {
	SHA256     string   `json:"sha256"`
	Servers    []string `json:"servers"`
	Encryption *rawEnc  `json:"encryption,omitempty"`
	Metadata   *rawMeta `json:"metadata,omitempty"`
}

type rawPayload struct {
	Version int        `json:"version"`
	Entries []rawEntry `json:"entries"`
}

// sanitizeEntry validates and normalizes a raw entry, or returns nil if it has
// no sha256. Mirrors sanitizeEntry in the TS: sha256 lowercased, encryption kept
// only when all three fields are present, folderPath trimmed of slashes,
// non-empty servers only.
func sanitizeEntry(r rawEntry) *PrivateEntry {
	if r.SHA256 == "" {
		return nil
	}
	e := &PrivateEntry{SHA256: strings.ToLower(r.SHA256)}
	if r.Encryption != nil && r.Encryption.Algorithm != "" && r.Encryption.Key != "" && r.Encryption.IV != "" {
		e.Encryption = &Encryption{
			Algorithm: r.Encryption.Algorithm,
			Key:       r.Encryption.Key,
			IV:        r.Encryption.IV,
		}
	}
	if r.Metadata != nil {
		e.Name = r.Metadata.Name
		e.Type = r.Metadata.Type
		e.Size = r.Metadata.Size
		e.FolderPath = strings.Trim(r.Metadata.FolderPath, "/")
	}
	for _, s := range r.Servers {
		if s != "" {
			e.Servers = append(e.Servers, s)
		}
	}
	return e
}

// ParsePayload parses a decrypted private-list payload (version 1). Unknown
// versions or malformed input yield an empty (unlocked) list, matching the TS.
func ParsePayload(decrypted string) PrivateList {
	var p rawPayload
	if json.Unmarshal([]byte(decrypted), &p) != nil {
		return PrivateList{}
	}
	if p.Version != 1 || p.Entries == nil {
		return PrivateList{}
	}
	list := PrivateList{}
	for _, r := range p.Entries {
		if e := sanitizeEntry(r); e != nil {
			list.Entries = append(list.Entries, *e)
		}
	}
	return list
}
