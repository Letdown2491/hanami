package dashboard

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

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
func (d *Dashboard) uploadPrivate(w http.ResponseWriter, r *http.Request, sess *session.Session, body []byte, filename, ctype string, wants func(string) bool, destFolder *folders.Folder) {
	ctx := r.Context()
	keyB64, ivB64, ciphertext, err := privblob.Encrypt(body)
	if err != nil {
		http.Error(w, "encryption failed", http.StatusInternalServerError)
		return
	}
	sha := blossom.SHA256Hex(ciphertext)

	// Store the ciphertext (generic type, the server must not infer anything).
	var stored []string
	var rows []transferRow
	if d.cfg.IsMember(sess.Pubkey) && wants(localTarget) {
		// Ciphertext stored as a generic blob: the server must not infer its type.
		err := d.keepLocal(ctx, sess.Pubkey, sha, "", "application/octet-stream", ciphertext)
		if err == nil {
			stored = append(stored, d.cfg.ServiceURL)
		}
		rows = append(rows, transferRow{Label: "This server", OK: err == nil, Note: okNote(err, "stored")})
	}
	names := d.serverNamesOf(r)
	for _, srv := range sess.Servers {
		if !wants(srv) {
			continue
		}
		if _, err := blossom.Upload(ctx, srv, ciphertext, "application/octet-stream", sess.Signer); err == nil {
			stored = append(stored, srv)
			rows = append(rows, transferRow{Label: serverLabel(names, srv), OK: true, Note: "uploaded"})
		} else {
			rows = append(rows, transferRow{Label: serverLabel(names, srv), OK: false, Note: encryptedUploadNote(err)})
		}
	}
	if len(stored) == 0 {
		rows = append(rows, transferRow{Label: "Encrypted blob", OK: false, Note: "couldn't store it anywhere"})
		d.renderTransfer(w, "Private upload failed", rows, "")
		return
	}

	size := int64(len(body))
	// Record the file as an encrypted drive node, so it shows in the drive-defined view.
	parent := drive.Root
	if destFolder != nil {
		parent = destFolder.Identifier // the folder's drive node id
	}
	node := drive.Node{
		Type: drive.TypeFile, Name: filename, Parent: parent, Public: false,
		BlobHash: sha, Size: size, MIME: ctype, Servers: stored,
		BlobKey: keyB64, BlobNonce: ivB64,
		PlainSHA: blossom.SHA256Hex(body), Dim: imageDim(body),
	}
	if _, err := d.createNode(ctx, sess, node); err != nil {
		rows = append(rows, transferRow{Label: "Drive", OK: false, Note: err.Error()})
	} else {
		rows = append([]transferRow{{Label: "Encrypted & filed", OK: true, Note: "private"}}, rows...)
	}
	d.invalidateCacheFor(sess.Pubkey)
	d.renderTransfer(w, "Uploaded “"+filename+"” privately", rows, uploadRefreshHref(r))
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
