package privatelist

import (
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
)

const testSHA = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"

// identity "decrypt" — the reference event's content IS the plaintext payload.
func identity(_, c string) (string, error) { return c, nil }

func TestDecodeFileEvent(t *testing.T) {
	key := strings.Repeat("ab", 32)   // 32-byte AES key, hex
	nonce := strings.Repeat("cd", 12) // 12-byte nonce, hex
	payload := `[["x","` + testSHA + `"],["encryption-algorithm","aes-gcm"],` +
		`["decryption-key","` + key + `"],["decryption-nonce","` + nonce + `"],` +
		`["m","image/png"],["size","42"],["name","p.png"],` +
		`["server","https://s.example"],["folder","/A/B/"]]`
	ev := &nostr.Event{Kind: FileKind, Content: payload, Tags: nostr.Tags{{"d", testSHA}}}

	e := DecodeFileEvent(ev, "pub", identity)
	if e == nil {
		t.Fatal("decode returned nil")
	}
	if e.SHA256 != testSHA || e.Type != "image/png" || e.Name != "p.png" {
		t.Fatalf("bad entry: %+v", e)
	}
	if e.Size == nil || *e.Size != 42 {
		t.Errorf("size = %v, want 42", e.Size)
	}
	if e.FolderPath != "A/B" {
		t.Errorf("folder = %q, want A/B (trimmed)", e.FolderPath)
	}
	if len(e.Servers) != 1 || e.Servers[0] != "https://s.example" {
		t.Errorf("servers = %v", e.Servers)
	}
	// hex key/nonce re-encoded to base64 for the existing serve path.
	kb, _ := hex.DecodeString(key)
	if e.Encryption == nil || e.Encryption.Key != base64.StdEncoding.EncodeToString(kb) {
		t.Errorf("key not re-encoded to base64: %+v", e.Encryption)
	}
	// Missing decryption material → nil (can't be served).
	bad := &nostr.Event{Kind: FileKind, Content: `[["x","` + testSHA + `"]]`, Tags: nostr.Tags{{"d", testSHA}}}
	if DecodeFileEvent(bad, "pub", identity) != nil {
		t.Error("entry without a key should decode to nil")
	}
}

func TestAssembleFilesNewestMinusDeletions(t *testing.T) {
	pub := "pub"
	a := testSHA
	old := &nostr.Event{Kind: FileKind, CreatedAt: 100, Tags: nostr.Tags{{"d", a}}}
	newer := &nostr.Event{Kind: FileKind, CreatedAt: 200, Tags: nostr.Tags{{"d", a}}}

	// Newest per d wins.
	got := assembleFiles([]*nostr.Event{old, newer}, nil, pub, FileKind)
	if len(got) != 1 || got[0].CreatedAt != 200 {
		t.Fatalf("want the newer event, got %+v", got)
	}
	// A later deletion removes it.
	del := &nostr.Event{Kind: 5, CreatedAt: 300, Tags: nostr.Tags{{"a", "30064:pub:" + a}}}
	if got := assembleFiles([]*nostr.Event{old, newer}, []*nostr.Event{del}, pub, FileKind); len(got) != 0 {
		t.Fatalf("deletion should remove the file, got %d", len(got))
	}
	// A deletion older than the newest version does NOT remove it (re-added).
	stale := &nostr.Event{Kind: 5, CreatedAt: 150, Tags: nostr.Tags{{"a", "30064:pub:" + a}}}
	if got := assembleFiles([]*nostr.Event{newer}, []*nostr.Event{stale}, pub, FileKind); len(got) != 1 {
		t.Fatalf("stale deletion should not remove a newer version, got %d", len(got))
	}
}
