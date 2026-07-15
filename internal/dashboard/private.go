package dashboard

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"time"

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

// Unlock derives the passphrase key for a passphrase-locked private list and
// caches it on the session, so the list's entries become visible. Networked
// (it reads the raw list from relays). Ports unlockPrivateList.
func (d *Dashboard) Unlock(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	// Return to the view the user unlocked from (with an ?unlock=fail hint on a
	// bad passphrase), rather than bouncing to root.
	back := backOf(r)
	failURL := back
	if strings.Contains(failURL, "?") {
		failURL += "&unlock=fail"
	} else {
		failURL += "?unlock=fail"
	}
	passphrase := r.PostFormValue("passphrase")
	if passphrase == "" || d.pool == nil || len(sess.Relays) == 0 {
		http.Redirect(w, r, failURL, http.StatusSeeOther)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	content := privatelist.FetchRaw(ctx, d.pool, sess.Relays, sess.Pubkey)
	key, err := privatelist.Unlock(content, passphrase)
	if err != nil {
		http.Redirect(w, r, failURL, http.StatusSeeOther)
		return
	}
	d.sessions.SetPassKey(sess.Token, key)
	http.Redirect(w, r, back, http.StatusSeeOther)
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
