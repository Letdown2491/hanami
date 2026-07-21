package dashboard

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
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

// loadPrivate is the dual-read: it merges the legacy kind:30000 list with the
// new per-file kind:30064 events (docs/private-files.md), unioned by ciphertext
// sha, so nothing is stranded during migration. New-format entries win on
// conflict. File events are NIP-44-decrypted through an event-ID cache, each
// decrypt is a bunker round-trip, so unchanged files aren't re-decrypted every
// 30s refresh.
func (d *Dashboard) loadPrivate(ctx context.Context, relays []string, pubkey string, decrypt privatelist.DecryptFunc, passKey []byte) privatelist.PrivateList {
	legacyEv := privatelist.FetchEvent(ctx, d.pool, relays, pubkey)
	var legacy privatelist.PrivateList
	if legacyEv != nil {
		legacy = privatelist.Decode(legacyEv.Content, pubkey, decrypt, passKey)
	}
	// Cache the successfully-decrypted legacy list + its event, so edits (delete)
	// don't have to do a second, flaky bunker decrypt to rewrite it.
	if legacyEv != nil && !legacy.Locked {
		d.mu.Lock()
		d.legacyCache[pubkey] = legacyCacheEntry{list: legacy, event: legacyEv, at: time.Now()}
		d.mu.Unlock()
	}
	events := privatelist.FetchFileEvents(ctx, d.pool, relays, pubkey)

	seen := make(map[string]bool)
	merged := privatelist.PrivateList{Locked: legacy.Locked}
	for _, ev := range events {
		e := d.decodeFileCached(ev, pubkey, decrypt)
		if e == nil || seen[e.SHA256] {
			continue
		}
		seen[e.SHA256] = true
		merged.Entries = append(merged.Entries, *e)
	}
	for _, e := range legacy.Entries {
		if seen[e.SHA256] {
			continue
		}
		seen[e.SHA256] = true
		merged.Entries = append(merged.Entries, e)
	}

	// Bound the decrypt cache to the events we just saw (addressable updates mint
	// new IDs; old versions are never re-fetched, so drop them).
	d.mu.Lock()
	for id := range d.fileCache {
		if !seenEvent(events, id) {
			delete(d.fileCache, id)
		}
	}
	d.mu.Unlock()
	return merged
}

func (d *Dashboard) decodeFileCached(ev *nostr.Event, pubkey string, decrypt privatelist.DecryptFunc) *privatelist.PrivateEntry {
	d.mu.Lock()
	if e, ok := d.fileCache[ev.ID]; ok {
		d.mu.Unlock()
		cp := e
		return &cp
	}
	d.mu.Unlock()
	e := privatelist.DecodeFileEvent(ev, pubkey, decrypt)
	if e != nil {
		d.mu.Lock()
		d.fileCache[ev.ID] = *e
		d.mu.Unlock()
	}
	return e
}

func seenEvent(events []*nostr.Event, id string) bool {
	for _, ev := range events {
		if ev.ID == id {
			return true
		}
	}
	return false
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

// publishFileEvent writes one private file as a kind:30064 addressable event
// (docs/private-files.md): the NIP-94/encrypted-file tag vocabulary, NIP-44
// self-encrypted, `d = x = ciphertext sha` so re-uploads replace in place. Key
// and nonce are re-encoded base64 → hex to match the standard vocabulary.
func (d *Dashboard) publishFileEvent(ctx context.Context, sess *session.Session, e privatelist.PrivateEntry) error {
	tags := [][]string{{"x", e.SHA256}}
	if e.Encryption != nil {
		alg := e.Encryption.Algorithm
		if alg == "" {
			alg = "aes-gcm"
		}
		tags = append(tags,
			[]string{"encryption-algorithm", alg},
			[]string{"decryption-key", b64ToHex(e.Encryption.Key)},
			[]string{"decryption-nonce", b64ToHex(e.Encryption.IV)},
		)
	}
	if e.Type != "" {
		tags = append(tags, []string{"m", e.Type})
	}
	if e.Size != nil {
		tags = append(tags, []string{"size", strconv.FormatInt(*e.Size, 10)})
	}
	if e.Name != "" {
		tags = append(tags, []string{"name", e.Name})
	}
	if e.PlainSHA != "" {
		tags = append(tags, []string{"ox", e.PlainSHA})
	}
	if e.Dim != "" {
		tags = append(tags, []string{"dim", e.Dim})
	}
	alt := e.Alt
	if alt == "" {
		alt = e.Name
	}
	if alt != "" {
		tags = append(tags, []string{"alt", alt})
	}
	for _, s := range e.Servers {
		tags = append(tags, []string{"server", s})
	}
	if e.FolderPath != "" {
		tags = append(tags, []string{"folder", e.FolderPath})
	}
	payload, err := json.Marshal(tags)
	if err != nil {
		return err
	}
	content, err := sess.Signer.NIP44Encrypt(ctx, sess.Pubkey, string(payload))
	if err != nil {
		return err
	}
	return d.publish(ctx, sess, nostr.Event{
		Kind: privatelist.FileKind, Content: content,
		Tags: nostr.Tags{nostr.Tag{"d", e.SHA256}},
	})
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
