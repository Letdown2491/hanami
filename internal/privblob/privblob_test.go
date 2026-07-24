package privblob

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"io"
	"testing"
)

// TestSegmentNonceBytes pins the exact 12-byte nonce layout (an 11-byte big-endian
// counter then a 1-byte flag) so a refactor can't silently change the counter
// position, endianness, or the last-flag and still round-trip. This is the
// multi-segment/counter coverage the single-segment format vector can't give.
func TestSegmentNonceBytes(t *testing.T) {
	cases := []struct {
		counter uint64
		last    bool
		want    []byte
	}{
		{0, false, []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x00}},
		{0, true, []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x01}},
		{1, false, []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0x00}},   // BE counter, low byte at index 10
		{258, false, []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 2, 0x00}}, // 258 = 0x0102
	}
	for _, c := range cases {
		if got := segmentNonce(c.counter, c.last); !bytes.Equal(got, c.want) {
			t.Errorf("segmentNonce(%d, %v) = %x, want %x", c.counter, c.last, got, c.want)
		}
	}
}

// PlainSizeFromCiphertext must recover the exact plaintext length from a
// segmented blob's ciphertext length, so a share can build a SegmentReader
// without the recorded size.
func TestPlainSizeFromCiphertext(t *testing.T) {
	key := fixedKey()
	for _, n := range []int{0, 1, 100, SegmentSize - 1, SegmentSize, SegmentSize + 1, 2 * SegmentSize, 3*SegmentSize + 7} {
		var ct bytes.Buffer
		if err := EncryptStream(&ct, bytes.NewReader(make([]byte, n)), key); err != nil {
			t.Fatal(err)
		}
		if got := PlainSizeFromCiphertext(int64(ct.Len())); got != int64(n) {
			t.Errorf("n=%d: derived plaintext size %d, want %d (ctLen=%d)", n, got, n, ct.Len())
		}
	}
}

func TestSegmentReader(t *testing.T) {
	key := fixedKey()
	for _, n := range []int{0, 1, SegmentSize, SegmentSize + 100, 3*SegmentSize + 7} {
		plain := make([]byte, n)
		if _, err := rand.Read(plain); err != nil {
			t.Fatal(err)
		}
		var ct bytes.Buffer
		if err := EncryptStream(&ct, bytes.NewReader(plain), key); err != nil {
			t.Fatalf("n=%d encrypt: %v", n, err)
		}
		sr, err := NewSegmentReader(bytes.NewReader(ct.Bytes()), key, int64(n))
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(sr)
		if err != nil {
			t.Fatalf("n=%d readall: %v", n, err)
		}
		if !bytes.Equal(got, plain) {
			t.Fatalf("n=%d full read mismatch", n)
		}
		if n > 10 { // seek to a middle offset, read the tail (media seeking)
			off := int64(n / 3)
			if _, err := sr.Seek(off, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			tail, err := io.ReadAll(sr)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(tail, plain[off:]) {
				t.Fatalf("n=%d seek-read mismatch", n)
			}
		}
	}
}

// fixedKey is a deterministic 0x00..0x1f key for stable, reproducible vectors.
func fixedKey() []byte {
	k := make([]byte, KeySize)
	for i := range k {
		k[i] = byte(i)
	}
	return k
}

// segments returns the number of segments a plaintext of n bytes encrypts to
// (empty is one empty segment; an exact multiple of SegmentSize is not padded
// with a trailing empty segment).
func segments(n int) int {
	if n == 0 {
		return 1
	}
	return (n + SegmentSize - 1) / SegmentSize
}

func TestRoundTripSizes(t *testing.T) {
	key := fixedKey()
	sizes := []int{0, 1, 100, SegmentSize - 1, SegmentSize, SegmentSize + 1, 2 * SegmentSize, 2*SegmentSize + 123, 5*SegmentSize + 7}
	for _, n := range sizes {
		plain := make([]byte, n)
		if _, err := rand.Read(plain); err != nil {
			t.Fatal(err)
		}
		var ct bytes.Buffer
		if err := EncryptStream(&ct, bytes.NewReader(plain), key); err != nil {
			t.Fatalf("n=%d encrypt: %v", n, err)
		}
		if want := n + segments(n)*tagSize; ct.Len() != want {
			t.Errorf("n=%d ciphertext len = %d, want %d", n, ct.Len(), want)
		}
		var out bytes.Buffer
		if err := DecryptStream(&out, bytes.NewReader(ct.Bytes()), key); err != nil {
			t.Fatalf("n=%d decrypt: %v", n, err)
		}
		if !bytes.Equal(out.Bytes(), plain) {
			t.Errorf("n=%d round-trip mismatch", n)
		}
	}
}

// A fixed key + plaintext must produce identical ciphertext every time: the
// nonces are derived (no stored/random IV), so encryption is deterministic.
func TestDeterministic(t *testing.T) {
	key := fixedKey()
	plain := []byte("deterministic segmented aead, no stored nonce")
	var a, b bytes.Buffer
	if err := EncryptStream(&a, bytes.NewReader(plain), key); err != nil {
		t.Fatal(err)
	}
	if err := EncryptStream(&b, bytes.NewReader(plain), key); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Fatal("ciphertext not deterministic for a fixed key")
	}
}

func TestWrongKeyRejected(t *testing.T) {
	var ct bytes.Buffer
	if err := EncryptStream(&ct, bytes.NewReader([]byte("secret")), fixedKey()); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := DecryptStream(&out, bytes.NewReader(ct.Bytes()), make([]byte, KeySize)); err == nil {
		t.Fatal("expected wrong-key decrypt to fail the tag")
	}
}

// Dropping the real final segment must fail: the new tail segment was sealed with
// the normal flag but is now opened with the last flag, so its tag mismatches.
func TestTruncationDetected(t *testing.T) {
	key := fixedKey()
	plain := make([]byte, 2*SegmentSize+10)
	if _, err := rand.Read(plain); err != nil {
		t.Fatal(err)
	}
	var ct bytes.Buffer
	if err := EncryptStream(&ct, bytes.NewReader(plain), key); err != nil {
		t.Fatal(err)
	}
	truncated := ct.Bytes()[:2*(SegmentSize+tagSize)] // drop the short final segment
	var out bytes.Buffer
	if err := DecryptStream(&out, bytes.NewReader(truncated), key); err == nil {
		t.Fatal("expected a truncated blob to fail decryption")
	}
}

// Swapping two segments must fail: each nonce ties a segment to its position.
func TestReorderDetected(t *testing.T) {
	key := fixedKey()
	plain := make([]byte, 3*SegmentSize)
	if _, err := rand.Read(plain); err != nil {
		t.Fatal(err)
	}
	var ct bytes.Buffer
	if err := EncryptStream(&ct, bytes.NewReader(plain), key); err != nil {
		t.Fatal(err)
	}
	b := ct.Bytes()
	seg := SegmentSize + tagSize
	s0 := append([]byte{}, b[0:seg]...)
	copy(b[0:seg], b[seg:2*seg])
	copy(b[seg:2*seg], s0)
	var out bytes.Buffer
	if err := DecryptStream(&out, bytes.NewReader(b), key); err == nil {
		t.Fatal("expected reordered segments to fail decryption")
	}
}

func TestBitFlipDetected(t *testing.T) {
	var ct bytes.Buffer
	if err := EncryptStream(&ct, bytes.NewReader([]byte("integrity please")), fixedKey()); err != nil {
		t.Fatal(err)
	}
	b := ct.Bytes()
	b[0] ^= 0x01
	var out bytes.Buffer
	if err := DecryptStream(&out, bytes.NewReader(b), fixedKey()); err == nil {
		t.Fatal("expected a flipped ciphertext bit to fail the tag")
	}
}

func TestBufferedWrappers(t *testing.T) {
	plain := []byte("wrapper round trip 🌸")
	keyB64, ct, err := Encrypt(plain)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecryptB64(keyB64, ct)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatal("buffered wrapper round-trip mismatch")
	}
}

// Legacy whole-file golden vector: a blob produced by Node's WebCrypto
// (subtle.encrypt, AES-256-GCM) in the pre-segmented daemon. Migrated/legacy
// private nodes carry a blobNonce and are read via DecryptWholeFileB64; this
// proves that read path stays byte-compatible with data already on users' servers.
func TestDecryptWholeFileGoldenVector(t *testing.T) {
	const (
		keyB64    = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="
		ivB64     = "oKGio6Slpqeoqaqr"
		cipherB64 = "jn0QQSrnIs8QDPGycx/gqR/eNXSyVcL4vOixI5k32el46GcPMK7rjDKFWwjGCadnhqj9nKZwtw=="
		want      = "hello, private world — 日本語 🌸"
	)
	ct, err := base64.StdEncoding.DecodeString(cipherB64)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecryptWholeFileB64(keyB64, ivB64, ct)
	if err != nil {
		t.Fatalf("whole-file decrypt: %v", err)
	}
	if string(got) != want {
		t.Fatalf("plaintext mismatch: got %q want %q", got, want)
	}
	if _, err := DecryptWholeFileB64(base64.StdEncoding.EncodeToString(make([]byte, 32)), ivB64, ct); err == nil {
		t.Fatal("expected wrong-key whole-file decrypt to fail")
	}
}

// Format-stability regression: a fixed key + plaintext must always produce this
// exact ciphertext, so an accidental change to the on-wire format is caught.
// (Value captured from this implementation; see TestRoundTripSizes/Deterministic
// for the correctness proofs.)
func TestFormatVector(t *testing.T) {
	var ct bytes.Buffer
	if err := EncryptStream(&ct, bytes.NewReader([]byte("hello, private world — 日本語 🌸")), fixedKey()); err != nil {
		t.Fatal(err)
	}
	got := base64.StdEncoding.EncodeToString(ct.Bytes())
	const want = formatVector
	if want != "" && got != want {
		t.Fatalf("segmented format changed:\n got  %s\n want %s", got, want)
	}
	if want == "" {
		t.Logf("captured format vector: %s", got)
	}
}

const formatVector = "fbPTkCvYEG58RydYmMMagHrtcDBEUNQQU+aUfMCs37aQCEcBt6A8t3jdqKKCarQ/IPz09FGXZw=="
