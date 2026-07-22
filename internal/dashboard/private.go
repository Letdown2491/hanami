package dashboard

import (
	"bytes"
	"context"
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

	plain, err := d.privatePlaintext(r.Context(), sess, entry)
	if err != nil {
		http.Error(w, "encrypted blob unavailable", http.StatusNotFound)
		return
	}

	// Serve with a sniff-proof content-type (never the attacker-influenced
	// entry.Type): media inline, everything else as a download. Same protection
	// as the public /blob proxy.
	w.Header().Set("cache-control", "private, no-store")
	serveBlobSafely(w, r, sha, bytes.NewReader(plain))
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
	// plaintext copy) through the ingest limiter, matching the write paths, so a
	// burst of private-blob reads can't OOM the daemon. This returns before the
	// caller serves, so the slot never spans the client stream.
	if !d.ingest.acquire(ctx) {
		return nil, context.Canceled
	}
	defer d.ingest.release()
	ciphertext, err := blossom.FetchBlob(ctx, d.store, sources, entry.SHA256, sess.Signer)
	if err != nil {
		return nil, err
	}
	return privblob.DecryptB64(entry.Encryption.Key, entry.Encryption.IV, ciphertext)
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
