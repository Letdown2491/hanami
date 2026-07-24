// Package privblob encrypts and decrypts private file blobs with a STREAM-style
// segmented AEAD (the encrypted-drive NIP's "Large files" format): the plaintext
// is split into fixed 64 KiB segments, each sealed on its own with AES-256-GCM
// under the file's 32-byte key and a nonce derived from its position, then the
// segment outputs are concatenated into ONE content-addressed blob. No nonce is
// stored: it is the segment counter plus a last-segment flag, so encrypt/decrypt
// run one segment at a time with bounded memory (no full-file buffering), the
// blob stays a single sha256 (content-addressing intact), reordering or
// truncating segments fails the tag, and a file that fits in one segment is just
// the N=1 case. See docs/nip-encrypted-drive.md and privblob_test.go for vectors.
package privblob

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	// SegmentSize is the plaintext bytes per segment (64 KiB). Every segment but
	// the last is exactly this size; the last may be shorter, including empty.
	SegmentSize = 65536
	// KeySize is the AES-256 key length.
	KeySize = 32

	tagSize    = 16 // AES-GCM tag appended to each segment
	nonceSize  = 12 // 11-byte big-endian counter || 1-byte last-flag
	flagNormal = 0x00
	flagLast   = 0x01
)

// segmentNonce builds the 12-byte nonce for a segment: an 11-byte big-endian
// counter (the low 8 bytes carry the value; a real file never needs more) plus a
// 1-byte flag, 0x01 on the final segment and 0x00 otherwise. A fresh random
// per-file key means no (key, nonce) pair is ever reused across files.
func segmentNonce(counter uint64, last bool) []byte {
	nonce := make([]byte, nonceSize)
	binary.BigEndian.PutUint64(nonce[3:11], counter) // nonce[0:3] stay zero
	if last {
		nonce[11] = flagLast
	} else {
		nonce[11] = flagNormal
	}
	return nonce
}

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("privblob: key is %d bytes, want %d", len(key), KeySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block) // 12-byte nonce, 16-byte tag, matching the format
}

// readFull reads up to len(buf) bytes and reports whether the stream ended. It
// distinguishes a full read (more may follow), a short read (this is the tail),
// and a clean EOF (nothing left).
func readFull(src io.Reader, buf []byte) (n int, eof bool, err error) {
	n, err = io.ReadFull(src, buf)
	switch err {
	case nil:
		return n, false, nil
	case io.ErrUnexpectedEOF:
		return n, true, nil
	case io.EOF:
		return 0, true, nil
	default:
		return 0, false, err
	}
}

// EncryptStream reads plaintext from src and writes the segmented ciphertext blob
// to dst under key (32 bytes). It reads one segment ahead so it can mark the
// final segment, holding at most two segments in memory regardless of file size.
func EncryptStream(dst io.Writer, src io.Reader, key []byte) error {
	gcm, err := newGCM(key)
	if err != nil {
		return err
	}
	curBuf := make([]byte, SegmentSize)
	nextBuf := make([]byte, SegmentSize)

	nCur, curEOF, err := readFull(src, curBuf)
	if err != nil {
		return err
	}
	if nCur == 0 && curEOF {
		// Empty plaintext: a single empty final segment (just its tag).
		_, err = dst.Write(gcm.Seal(nil, segmentNonce(0, true), nil, nil))
		return err
	}

	counter := uint64(0)
	for {
		last := curEOF
		var nNext int
		var nextEOF bool
		if !curEOF {
			nNext, nextEOF, err = readFull(src, nextBuf)
			if err != nil {
				return err
			}
			if nNext == 0 {
				last = true // cur was a full segment but nothing follows
			}
		}
		if _, err := dst.Write(gcm.Seal(nil, segmentNonce(counter, last), curBuf[:nCur], nil)); err != nil {
			return err
		}
		if last {
			return nil
		}
		curBuf, nextBuf = nextBuf, curBuf // reuse buffers
		nCur, curEOF = nNext, nextEOF
		counter++
	}
}

// DecryptStream reads a segmented ciphertext blob from src and writes the
// plaintext to dst under key. It reads one segment ahead to know which segment is
// final, so a truncated blob (its real final segment removed) makes an earlier
// segment fail the last-flag tag check rather than returning a short file.
func DecryptStream(dst io.Writer, src io.Reader, key []byte) error {
	gcm, err := newGCM(key)
	if err != nil {
		return err
	}
	segLen := SegmentSize + tagSize
	curBuf := make([]byte, segLen)
	nextBuf := make([]byte, segLen)

	nCur, curEOF, err := readFull(src, curBuf)
	if err != nil {
		return err
	}
	if nCur == 0 {
		return errors.New("privblob: empty ciphertext blob")
	}

	counter := uint64(0)
	for {
		last := curEOF
		var nNext int
		var nextEOF bool
		if !curEOF {
			nNext, nextEOF, err = readFull(src, nextBuf)
			if err != nil {
				return err
			}
			if nNext == 0 {
				last = true
			}
		}
		plain, err := gcm.Open(nil, segmentNonce(counter, last), curBuf[:nCur], nil)
		if err != nil {
			return fmt.Errorf("privblob: segment %d decrypt failed (bad key, or corrupt/truncated blob): %w", counter, err)
		}
		if _, err := dst.Write(plain); err != nil {
			return err
		}
		if last {
			return nil
		}
		curBuf, nextBuf = nextBuf, curBuf
		nCur, curEOF = nNext, nextEOF
		counter++
	}
}

// PlainSizeFromCiphertext derives the plaintext length of a segmented blob from
// its ciphertext length, for a caller that has the stored blob but not the
// recorded plaintext size (e.g. a share serving straight off the ciphertext).
// Each full segment contributes SegmentSize+tagSize bytes; the last contributes
// its (possibly short) plaintext plus one tag.
func PlainSizeFromCiphertext(ctSize int64) int64 {
	if ctSize <= tagSize { // empty plaintext is a single 16-byte tag-only segment
		return 0
	}
	seg := int64(SegmentSize + tagSize)
	full := ctSize / seg
	if rem := ctSize % seg; rem > 0 {
		if rem <= tagSize {
			// Invalid ciphertext length: a real non-empty last segment is at least one
			// plaintext byte plus a full 16-byte tag. Never happens for a content-
			// addressed valid blob; refuse to compute a negative tail.
			return 0
		}
		return full*SegmentSize + (rem - tagSize)
	}
	return full * SegmentSize
}

// GenerateKey returns a fresh random 32-byte AES-256 key.
func GenerateKey() ([]byte, error) {
	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, nil
}

// Encrypt is the buffered convenience wrapper: it generates a fresh per-file key
// and returns it (base64) plus the whole segmented ciphertext. Callers that can
// stream should use EncryptStream to avoid holding the blob in memory.
func Encrypt(plaintext []byte) (keyB64 string, ciphertext []byte, err error) {
	key, err := GenerateKey()
	if err != nil {
		return "", nil, err
	}
	var buf bytes.Buffer
	if err := EncryptStream(&buf, bytes.NewReader(plaintext), key); err != nil {
		return "", nil, err
	}
	return base64.StdEncoding.EncodeToString(key), buf.Bytes(), nil
}

// Decrypt is the buffered wrapper over DecryptStream.
func Decrypt(key, ciphertext []byte) ([]byte, error) {
	var buf bytes.Buffer
	if err := DecryptStream(&buf, bytes.NewReader(ciphertext), key); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// DecryptB64 is Decrypt with the base64 key as stored in a drive node's blobKey.
func DecryptB64(keyB64 string, ciphertext []byte) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(keyB64)
	if err != nil {
		return nil, fmt.Errorf("privblob: bad key base64: %w", err)
	}
	return Decrypt(key, ciphertext)
}

// --- Legacy whole-file format (read-only) ---

// DecryptWholeFile decrypts a blob in the pre-segmented whole-file AES-256-GCM
// format: one Seal over the entire plaintext with a stored 12-byte nonce. hanami
// no longer writes this (new private blobs are segmented), but Bloom-migrated and
// pre-segmented drive nodes carry a blobNonce and are read through here. A node
// with no blobNonce is segmented; decrypt it with Decrypt/DecryptStream instead.
func DecryptWholeFile(key, iv, ciphertext []byte) ([]byte, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("privblob: key is %d bytes, want %d", len(key), KeySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCMWithNonceSize(block, len(iv))
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, iv, ciphertext, nil)
	if err != nil {
		return nil, fmt.Errorf("privblob: whole-file decrypt failed (bad key/iv or corrupt blob): %w", err)
	}
	return plain, nil
}

// DecryptWholeFileB64 is DecryptWholeFile with the base64 key and iv stored on a
// legacy private node's blobKey/blobNonce.
func DecryptWholeFileB64(keyB64, ivB64 string, ciphertext []byte) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(keyB64)
	if err != nil {
		return nil, fmt.Errorf("privblob: bad key base64: %w", err)
	}
	iv, err := base64.StdEncoding.DecodeString(ivB64)
	if err != nil {
		return nil, fmt.Errorf("privblob: bad iv base64: %w", err)
	}
	return DecryptWholeFile(key, iv, ciphertext)
}

// SegmentReader presents the plaintext of a segmented blob as an io.ReadSeeker,
// decrypting one segment at a time on demand. It lets a handler stream a large
// private file to an HTTP response, honoring Range/seek, without ever buffering
// the whole plaintext. ct is the seekable ciphertext (e.g. the store's LoadBlob);
// plainSize is the plaintext length (a drive node's Size), used to locate the
// final segment (which carries the last-flag in its nonce).
type SegmentReader struct {
	ct        io.ReadSeeker
	gcm       cipher.AEAD
	plainSize int64
	lastSeg   uint64
	pos       int64
	seg       []byte // decrypted bytes of segIdx
	segIdx    uint64
	segOK     bool
}

// NewSegmentReader wraps a seekable ciphertext for on-the-fly plaintext reads.
func NewSegmentReader(ct io.ReadSeeker, key []byte, plainSize int64) (*SegmentReader, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	var last uint64
	if plainSize > 0 {
		last = uint64((plainSize - 1) / SegmentSize)
	}
	sr := &SegmentReader{ct: ct, gcm: gcm, plainSize: plainSize, lastSeg: last}
	if plainSize == 0 {
		// A 0-byte plaintext is one empty (tag-only) segment; Read never touches it, so
		// authenticate it here for parity with DecryptStream rather than serving an
		// empty file whose tag was never verified.
		if err := sr.load(0); err != nil {
			return nil, err
		}
	}
	return sr, nil
}

func (s *SegmentReader) load(idx uint64) error {
	if _, err := s.ct.Seek(int64(idx)*int64(SegmentSize+tagSize), io.SeekStart); err != nil {
		return err
	}
	plainLen := SegmentSize
	if idx == s.lastSeg {
		plainLen = int(s.plainSize - int64(idx)*SegmentSize)
		if plainLen < 0 {
			plainLen = 0
		}
	}
	buf := make([]byte, plainLen+tagSize)
	if _, err := io.ReadFull(s.ct, buf); err != nil {
		return err
	}
	plain, err := s.gcm.Open(nil, segmentNonce(idx, idx == s.lastSeg), buf, nil)
	if err != nil {
		return fmt.Errorf("privblob: segment %d decrypt failed: %w", idx, err)
	}
	s.seg, s.segIdx, s.segOK = plain, idx, true
	return nil
}

func (s *SegmentReader) Read(p []byte) (int, error) {
	if s.pos >= s.plainSize {
		return 0, io.EOF
	}
	idx := uint64(s.pos / SegmentSize)
	if !s.segOK || s.segIdx != idx {
		if err := s.load(idx); err != nil {
			return 0, err
		}
	}
	off := int(s.pos % SegmentSize)
	if off >= len(s.seg) {
		return 0, io.EOF
	}
	n := copy(p, s.seg[off:])
	s.pos += int64(n)
	return n, nil
}

func (s *SegmentReader) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = s.pos + offset
	case io.SeekEnd:
		abs = s.plainSize + offset
	default:
		return 0, errors.New("privblob: invalid seek whence")
	}
	if abs < 0 {
		return 0, errors.New("privblob: negative position")
	}
	s.pos = abs
	return abs, nil
}
