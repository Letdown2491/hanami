package dashboard

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"time"

	khatrublossom "github.com/fiatjaf/khatru/blossom"
	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/blossom"
	"hanami/internal/drive"
	"hanami/internal/folders"
	"hanami/internal/privatelist"
	"hanami/internal/privblob"
	"hanami/internal/session"
)

// legacyCacheEntry holds the last successfully-decrypted legacy list + its raw
// event, so a rewrite (delete) can skip a second bunker decrypt.
type legacyCacheEntry struct {
	list  privatelist.PrivateList
	event *nostr.Event
	at    time.Time
}

// loadPrivate reads the legacy Bloom private list: a single encrypted kind:30000
// event (d="private"). It is read only by the Bloom -> drive migration; the live
// drive view builds its private entries from the drive tree, not from here. A
// successfully decrypted list is cached so a rewrite (delete) can skip a second,
// flaky bunker decrypt.
func (d *Dashboard) loadPrivate(ctx context.Context, relays []string, pubkey string, decrypt privatelist.DecryptFunc, passKey []byte) privatelist.PrivateList {
	legacyEv := privatelist.FetchEvent(ctx, d.pool, relays, pubkey)
	if legacyEv == nil {
		return privatelist.PrivateList{}
	}
	legacy := privatelist.Decode(legacyEv.Content, pubkey, decrypt, passKey)
	if !legacy.Locked {
		d.mu.Lock()
		d.legacyCache[pubkey] = legacyCacheEntry{list: legacy, event: legacyEv, at: time.Now()}
		d.mu.Unlock()
	}
	return legacy
}

// uploadPrivate encrypts a file, stores the ciphertext as a content-addressed
// blob on the chosen destinations, and records the per-file key + metadata as an
// encrypted drive node. The plaintext never leaves the daemon, and servers only
// ever see ciphertext. Requires a signer (to publish the node).
// countWriter tallies the bytes written through it (for the plaintext size while
// streaming), discarding the data itself.
type countWriter struct{ n *int64 }

func (c countWriter) Write(p []byte) (int, error) { *c.n += int64(len(p)); return len(p), nil }

// uploadPrivate encrypts the plaintext from src with the segmented AEAD and stores
// the single ciphertext blob, all streaming: it spools the ciphertext into the
// local store (content-addressed, hashed as it writes) while tallying the
// plaintext hash (ox) and size, then streams that stored ciphertext out to each
// chosen remote server. Nothing larger than a couple of segments is ever held in
// memory, so a multi-GB private file uploads without OOM. dim, when known (the
// handler computes it for buffered images), is recorded on the node.
func (d *Dashboard) uploadPrivate(w http.ResponseWriter, r *http.Request, sess *session.Session, src io.Reader, filename, ctype, dim string, wants func(string) bool, destFolder *folders.Folder, releaseIngest func()) {
	ctx := r.Context()
	key, err := privblob.GenerateKey()
	if err != nil {
		http.Error(w, "encryption failed", http.StatusInternalServerError)
		return
	}

	// Encrypt-stream the plaintext into the store as one ciphertext blob, hashing
	// the plaintext (ox) and counting its size as the encryptor reads it.
	oxHash := sha256.New()
	var plainSize int64
	teeSrc := io.TeeReader(src, io.MultiWriter(oxHash, countWriter{&plainSize}))
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(privblob.EncryptStream(pw, teeSrc, key)) }()
	blobSha, ctSize, err := d.store.StoreBlobStream(ctx, pr)
	pr.CloseWithError(err) // unblock the encrypt goroutine if the store read stopped early
	if err != nil {
		http.Error(w, "couldn't store the encrypted file", http.StatusInternalServerError)
		return
	}
	ox := hex.EncodeToString(oxHash.Sum(nil))

	// The ciphertext is spooled to disk now (the memory-bounded work is done), so
	// release the ingest slot before the network-bound remote-upload phase: a slow
	// remote must not pin a scarce slot and starve other ingestions (audit F-B1/#6).
	if releaseIngest != nil {
		releaseIngest()
	}

	var stored []string
	var rows []transferRow
	locallyKept := false
	if d.cfg.IsMember(sess.Pubkey) && wants(localTarget) {
		keepErr := d.keepStreamed(ctx, sess.Pubkey, blobSha, ctSize, "application/octet-stream")
		if keepErr == nil {
			stored = append(stored, d.cfg.ServiceURL)
			locallyKept = true
		}
		rows = append(rows, transferRow{Label: "This server", OK: locallyKept, Note: okNote(keepErr, "stored")})
	}
	names := d.serverNamesOf(r)
	for _, srv := range sess.Servers {
		if !wants(srv) {
			continue
		}
		rc, err := d.store.LoadBlob(ctx, blobSha, "")
		if err != nil {
			rows = append(rows, transferRow{Label: serverLabel(names, srv), OK: false, Note: "spool read failed"})
			continue
		}
		_, upErr := blossom.UploadStream(ctx, srv, rc, blobSha, ctSize, "application/octet-stream", sess.Signer)
		if c, ok := rc.(io.Closer); ok {
			c.Close()
		}
		if upErr == nil {
			stored = append(stored, srv)
			rows = append(rows, transferRow{Label: serverLabel(names, srv), OK: true, Note: "uploaded"})
		} else {
			rows = append(rows, transferRow{Label: serverLabel(names, srv), OK: false, Note: encryptedUploadNote(upErr)})
		}
	}
	// If no local copy was kept, the store blob was only a spool for the remote
	// uploads; drop the now-unowned bytes (DeleteBlob no-ops if a row claims them).
	if !locallyKept {
		_ = d.store.DeleteBlob(ctx, blobSha, "")
	}

	if len(stored) == 0 {
		rows = append(rows, transferRow{Label: "Encrypted blob", OK: false, Note: "couldn't store it anywhere"})
		d.renderTransfer(w, "Private upload failed", rows, "")
		return
	}

	parent := drive.Root
	if destFolder != nil {
		parent = destFolder.Identifier // the folder's drive node id
	}
	node := drive.Node{
		Type: drive.TypeFile, Name: filename, Parent: parent, Public: false,
		BlobHash: blobSha, Size: plainSize, MIME: ctype, Servers: stored,
		BlobKey: base64.StdEncoding.EncodeToString(key), Encv: 1,
		PlainSHA: ox, Dim: dim,
	}
	if _, err := d.createNode(ctx, sess, node); err != nil {
		// The ciphertext stored but no node references it, and the per-file key is only
		// in memory, so it would be an undecryptable orphan consuming quota. Roll back:
		// drop the local ownership + bytes and best-effort delete from the remotes.
		if locallyKept {
			_ = d.store.Release(ctx, blobSha, sess.Pubkey)
		}
		_ = d.store.DeleteBlob(ctx, blobSha, "")
		for _, srv := range stored {
			if srv != d.cfg.ServiceURL {
				_ = blossom.Delete(ctx, srv, blobSha, sess.Signer)
			}
		}
		rows = append(rows, transferRow{Label: "Drive", OK: false, Note: err.Error()})
	} else {
		rows = append([]transferRow{{Label: "Encrypted & filed", OK: true, Note: "private"}}, rows...)
	}
	d.invalidateCacheFor(sess.Pubkey)
	d.renderTransfer(w, "Uploaded “"+filename+"” privately", rows, uploadRefreshHref(r))
}

// keepStreamed records ownership of an already-stored blob (written via
// StoreBlobStream) for pubkey, after checking its size against quota. Mirrors
// keepLocal's quota selection but for bytes already on disk (so it calls Keep,
// not Put). Returns errQuotaExceeded if the member is over quota. Only ever
// reached inside an IsMember guard (uploadPrivate), so unlike keepLocal it omits
// the peer-backup aggregate ceiling, the !IsMember branch here is currently dead;
// add OverPeerBackupTotal here if a peer/non-member private path is introduced.
func (d *Dashboard) keepStreamed(ctx context.Context, pubkey, sha string, size int64, ctype string) error {
	quota := d.cfg.MemberQuota(pubkey)
	if !d.cfg.IsMember(pubkey) {
		quota = d.cfg.PeerQuotaFor(pubkey)
	}
	if d.store.OverQuota(pubkey, sha, size, quota) {
		return errQuotaExceeded
	}
	return d.store.Keep(ctx, khatrublossom.BlobDescriptor{
		URL:      d.cfg.ServiceURL + "/" + sha,
		SHA256:   sha,
		Size:     int(size),
		Type:     ctype,
		Uploaded: nostr.Now(),
	}, pubkey)
}

// encryptedUploadNote turns a raw upload error into a clear result-row note,
// translating the common case where a media-restricted server refuses an opaque
// encrypted blob (encrypted files can only live on servers that accept arbitrary
// uploads, the built-in store, or a Blossom server without a media allowlist).
func encryptedUploadNote(err error) string {
	low := strings.ToLower(err.Error())
	if strings.Contains(low, "415") || strings.Contains(low, "unsupported media") {
		return "rejected, accepts media types only, can’t store encrypted files"
	}
	return err.Error()
}

func b64ToHex(s string) string {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

// renderTransfer writes a per-target result modal. refreshHref, when non-empty,
// makes the modal refresh the grid + counts on load (after a successful upload).
func (d *Dashboard) renderTransfer(w http.ResponseWriter, title string, rows []transferRow, refreshHref string) {
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.transferModal.Execute(w, transferData{Title: title, Rows: rows, Picker: false, RefreshHref: refreshHref})
}
