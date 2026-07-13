package dashboard

import (
	"encoding/base64"
	"testing"
)

// The write path stores the AES key/nonce as hex (spec vocabulary); the read
// path (privatelist.DecodeFileEvent) converts back to base64. b64ToHex is the
// write-side half — confirm it's the clean inverse and fails closed.
func TestB64ToHex(t *testing.T) {
	raw := []byte{0xde, 0xad, 0xbe, 0xef, 0x00, 0x99}
	if got := b64ToHex(base64.StdEncoding.EncodeToString(raw)); got != "deadbeef0099" {
		t.Errorf("b64ToHex = %q, want deadbeef0099", got)
	}
	if b64ToHex("@@ not base64 @@") != "" {
		t.Error("malformed base64 should yield empty, not garbage")
	}
}
