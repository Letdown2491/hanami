package dashboard

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"strings"

	"hanami/internal/blossom"
	"hanami/internal/privatelist"
	"hanami/internal/privblob"
	"hanami/internal/session"
)

// PrivateBlob serves a decrypted private file: it looks up the per-file AES-GCM
// key in the user's (decrypted) private list, fetches the ciphertext by hash
// (local store first, then healing across servers), decrypts it, and streams the
// plaintext with Range support so <audio>/<video> can seek. The nsec is never
// involved. Ports src/blossom/privateBlob.ts. Requires a signing session, since
// opening the private list needs NIP-44 decryption.
func (d *Dashboard) PrivateBlob(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "view private files")
	if !ok {
		return
	}
	sha := strings.ToLower(r.URL.Query().Get("sha"))
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}

	_, priv, _ := d.cachedView(r.Context(), sess)

	entry := findPrivateEntry(priv, sha)
	if entry == nil {
		http.Error(w, "not a private file", http.StatusNotFound)
		return
	}

	// Fast path: a segmented blob (no stored nonce) held in the local store streams
	// straight to the response, decrypting one segment at a time with Range/seek, so
	// a large private file never buffers its whole plaintext. Content-type is still
	// sniff-proofed by serveBlobSafely (never the attacker-influenced entry.Type).
	if entry.Encryption != nil && entry.Encryption.IV == "" && d.store.Has(entry.SHA256) {
		if rs, lerr := d.store.LoadBlob(r.Context(), entry.SHA256, ""); lerr == nil {
			key, kerr := base64.StdEncoding.DecodeString(entry.Encryption.Key)
			var size int64
			if entry.Size != nil {
				size = *entry.Size
			}
			var sr *privblob.SegmentReader
			if kerr == nil {
				sr, kerr = privblob.NewSegmentReader(rs, key, size)
			}
			if kerr == nil {
				w.Header().Set("cache-control", "private, no-store")
				// A private SVG must render inline as an image (under serveSVG's script-locked
				// CSP), not stream as octet-stream. Peek only when the entry hints SVG (avoids
				// an extra decrypt on every other file) and confirm against the decrypted
				// bytes; SVGs are small, so buffering one is cheap.
				if privateMaybeSVG(entry) {
					head := make([]byte, 512)
					n, _ := io.ReadFull(sr, head)
					isSVG := looksLikeSVG(head[:n])
					if _, serr := sr.Seek(0, io.SeekStart); serr == nil && isSVG {
						if all, rerr := io.ReadAll(sr); rerr == nil {
							serveSVG(w, all)
							if c, ok := rs.(io.Closer); ok {
								c.Close()
							}
							return
						}
						_, _ = sr.Seek(0, io.SeekStart) // rewind and fall through to a normal serve
					}
				}
				serveBlobSafely(w, r, sha, sr)
				if c, ok := rs.(io.Closer); ok {
					c.Close()
				}
				return
			}
			if c, ok := rs.(io.Closer); ok {
				c.Close()
			}
		}
	}

	// Fallback: the legacy whole-file format, or a blob only on remote servers.
	// Buffered fetch + decrypt, bounded by the ingest limiter in privatePlaintext.
	plain, err := d.privatePlaintext(r.Context(), sess, entry)
	if err != nil {
		http.Error(w, "encrypted blob unavailable", http.StatusNotFound)
		return
	}
	w.Header().Set("cache-control", "private, no-store")
	if privateMaybeSVG(entry) && looksLikeSVG(plain) {
		serveSVG(w, plain) // inline, script-locked (see the fast path)
		return
	}
	serveBlobSafely(w, r, sha, bytes.NewReader(plain))
}

// privateMaybeSVG reports whether a private entry is worth peeking at for SVG content.
// entry.Type/Name are the user's own decrypted metadata, used only as a hint to decide
// whether to check; the actual inline-SVG decision is verified against the bytes.
func privateMaybeSVG(e *privatelist.PrivateEntry) bool {
	return e.Type == "image/svg+xml" || strings.HasSuffix(strings.ToLower(e.Name), ".svg")
}

// findPrivateEntry returns the decrypted private entry for a ciphertext hash, or
// nil if the sha isn't a (decryptable) private file.
func findPrivateEntry(priv privatelist.PrivateList, sha string) *privatelist.PrivateEntry {
	for i := range priv.Entries {
		if priv.Entries[i].SHA256 == sha && priv.Entries[i].Encryption != nil {
			return &priv.Entries[i]
		}
	}
	return nil
}

// privatePlaintext fetches a private entry's ciphertext (content-addressed, from
// any server holding it plus the built-in store) and decrypts it with the
// entry's per-file AES-GCM key. The nsec is never involved.
func (d *Dashboard) privatePlaintext(ctx context.Context, sess *session.Session, entry *privatelist.PrivateEntry) ([]byte, error) {
	sources := dedupeServers(entry.Servers, sess.Servers)
	// Gate the buffering fetch + decrypt (a whole blob, up to 512 MiB, plus its
	// plaintext copy) through the read-fetch limiter (separate from uploads, so a burst
	// of slow private-blob reads can't OOM the daemon NOR starve browser uploads). This
	// returns before the caller serves, so the slot never spans the client stream.
	if !d.readFetch.acquire(ctx) {
		return nil, context.Canceled
	}
	defer d.readFetch.release()
	ciphertext, err := blossom.FetchBlob(ctx, d.store, sources, entry.SHA256, sess.Signer)
	if err != nil {
		return nil, err
	}
	// Dual-format: a stored blobNonce (Encryption.IV) marks the legacy whole-file
	// GCM format (pre-segmented / Bloom-migrated); its absence marks the segmented
	// AEAD that new uploads write, whose nonces are derived, not stored.
	if entry.Encryption.IV != "" {
		return privblob.DecryptWholeFileB64(entry.Encryption.Key, entry.Encryption.IV, ciphertext)
	}
	return privblob.DecryptB64(entry.Encryption.Key, ciphertext)
}

func dedupeServers(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range append(append([]string{}, a...), b...) {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
