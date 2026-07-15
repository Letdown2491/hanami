package nip44check

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr/nip44"
)

type vectorFile struct {
	V2 struct {
		Valid struct {
			GetConversationKey []struct {
				Sec1            string `json:"sec1"`
				Pub2            string `json:"pub2"`
				ConversationKey string `json:"conversation_key"`
			} `json:"get_conversation_key"`
			EncryptDecrypt []struct {
				ConversationKey string `json:"conversation_key"`
				Nonce           string `json:"nonce"`
				Plaintext       string `json:"plaintext"`
				Payload         string `json:"payload"`
			} `json:"encrypt_decrypt"`
			EncryptDecryptLongMsg []struct {
				ConversationKey string `json:"conversation_key"`
				Nonce           string `json:"nonce"`
				Pattern         string `json:"pattern"`
				Repeat          int    `json:"repeat"`
				PlaintextSHA256 string `json:"plaintext_sha256"`
				PayloadSHA256   string `json:"payload_sha256"`
			} `json:"encrypt_decrypt_long_msg"`
		} `json:"valid"`
		Invalid struct {
			Decrypt []struct {
				ConversationKey string `json:"conversation_key"`
				Payload         string `json:"payload"`
				Note            string `json:"note"`
			} `json:"decrypt"`
			GetConversationKey []struct {
				Sec1 string `json:"sec1"`
				Pub2 string `json:"pub2"`
				Note string `json:"note"`
			} `json:"get_conversation_key"`
			EncryptMsgLengths []int `json:"encrypt_msg_lengths"`
		} `json:"invalid"`
	} `json:"v2"`
}

func hexTo32(t *testing.T, s string) [32]byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 32 {
		t.Fatalf("bad 32-byte hex %q: %v", s, err)
	}
	var out [32]byte
	copy(out[:], b)
	return out
}

func loadVectors(t *testing.T) vectorFile {
	t.Helper()
	// The paulmillr/nip44 reference vectors (Go testdata convention).
	data, err := os.ReadFile("testdata/nip44.vectors.json")
	if err != nil {
		t.Fatalf("read vectors: %v", err)
	}
	var vf vectorFile
	if err := json.Unmarshal(data, &vf); err != nil {
		t.Fatalf("parse vectors: %v", err)
	}
	return vf
}

func TestValidGetConversationKey(t *testing.T) {
	vf := loadVectors(t)
	for i, v := range vf.V2.Valid.GetConversationKey {
		// go-nostr's signature is GenerateConversationKey(pub, sk).
		ck, err := nip44.GenerateConversationKey(v.Pub2, v.Sec1)
		if err != nil {
			t.Fatalf("vector %d: unexpected error: %v", i, err)
		}
		if got := hex.EncodeToString(ck[:]); got != v.ConversationKey {
			t.Fatalf("vector %d: conversation key\n got %s\nwant %s", i, got, v.ConversationKey)
		}
	}
}

func TestValidEncryptDecrypt(t *testing.T) {
	vf := loadVectors(t)
	for i, v := range vf.V2.Valid.EncryptDecrypt {
		ck := hexTo32(t, v.ConversationKey)
		nonce, err := hex.DecodeString(v.Nonce)
		if err != nil {
			t.Fatalf("vector %d: bad nonce: %v", i, err)
		}
		got, err := nip44.Encrypt(v.Plaintext, ck, nip44.WithCustomNonce(nonce))
		if err != nil {
			t.Fatalf("vector %d: encrypt: %v", i, err)
		}
		if got != v.Payload {
			t.Fatalf("vector %d: encrypt payload mismatch\n got %s\nwant %s", i, got, v.Payload)
		}
		back, err := nip44.Decrypt(v.Payload, ck)
		if err != nil {
			t.Fatalf("vector %d: decrypt: %v", i, err)
		}
		if back != v.Plaintext {
			t.Fatalf("vector %d: decrypt mismatch\n got %q\nwant %q", i, back, v.Plaintext)
		}
	}
}

func TestInvalidDecryptRejected(t *testing.T) {
	vf := loadVectors(t)
	for i, v := range vf.V2.Invalid.Decrypt {
		ck := hexTo32(t, v.ConversationKey)
		if _, err := nip44.Decrypt(v.Payload, ck); err == nil {
			t.Fatalf("vector %d (%s): malformed ciphertext should be rejected", i, v.Note)
		}
	}
}

func TestInvalidConversationKeyRejected(t *testing.T) {
	vf := loadVectors(t)
	for i, v := range vf.V2.Invalid.GetConversationKey {
		if _, err := nip44.GenerateConversationKey(v.Pub2, v.Sec1); err == nil {
			t.Fatalf("vector %d (%s): bad conversation-key input should be rejected", i, v.Note)
		}
	}
}

// Long messages exercise the padding scheme at scale (up to the 65,535-byte max).
func TestValidEncryptDecryptLongMsg(t *testing.T) {
	vf := loadVectors(t)
	if len(vf.V2.Valid.EncryptDecryptLongMsg) == 0 {
		t.Fatal("no long-message vectors found")
	}
	for i, v := range vf.V2.Valid.EncryptDecryptLongMsg {
		ck := hexTo32(t, v.ConversationKey)
		nonce, err := hex.DecodeString(v.Nonce)
		if err != nil {
			t.Fatalf("vector %d: bad nonce: %v", i, err)
		}
		plaintext := strings.Repeat(v.Pattern, v.Repeat)
		if got := sha256Hex(plaintext); got != v.PlaintextSHA256 {
			t.Fatalf("vector %d: reconstructed plaintext sha\n got %s\nwant %s", i, got, v.PlaintextSHA256)
		}
		payload, err := nip44.Encrypt(plaintext, ck, nip44.WithCustomNonce(nonce))
		if err != nil {
			t.Fatalf("vector %d: encrypt: %v", i, err)
		}
		if got := sha256Hex(payload); got != v.PayloadSHA256 {
			t.Fatalf("vector %d: payload sha\n got %s\nwant %s", i, got, v.PayloadSHA256)
		}
		back, err := nip44.Decrypt(payload, ck)
		if err != nil {
			t.Fatalf("vector %d: decrypt: %v", i, err)
		}
		if back != plaintext {
			t.Fatalf("vector %d: decrypt mismatch (len %d, want %d)", i, len(back), len(plaintext))
		}
	}
}

// The hard NIP-44 v2 length bounds: a message must be 1..65,535 bytes; 0 and
// 65,536 must be rejected before encryption.
func TestInvalidEncryptMsgLengths(t *testing.T) {
	vf := loadVectors(t)
	if len(vf.V2.Invalid.EncryptMsgLengths) == 0 {
		t.Fatal("no encrypt-length vectors found")
	}
	var ck [32]byte // length is validated independent of the key
	ck[0] = 1
	for _, n := range vf.V2.Invalid.EncryptMsgLengths {
		if _, err := nip44.Encrypt(strings.Repeat("a", n), ck); err == nil {
			t.Errorf("encrypting a %d-byte message must be rejected (NIP-44 allows 1..65535)", n)
		}
	}
}

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}
