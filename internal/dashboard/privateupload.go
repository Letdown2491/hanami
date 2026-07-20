package dashboard

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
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

// encryptPrivateList re-encrypts a serialized list, preserving the event's
// existing lock mode: a passphrase envelope stays passphrase-locked (rewritten
// as Argon2id v3 when we hold the passphrase, else the existing envelope's key),
// and everything else uses NIP-44 self-encryption, the strong default for a new
// list. Shared by the upload, delete, and bulk-delete write paths.
func (d *Dashboard) encryptPrivateList(ctx context.Context, sess *session.Session, list privatelist.PrivateList, existingContent string) (string, error) {
	payload, err := privatelist.Serialize(list)
	if err != nil {
		return "", err
	}
	if privatelist.IsPassphraseEnvelope(existingContent) {
		return privatelist.ReencryptEnvelope(payload, existingContent, sess.PassKey)
	}
	return sess.Signer.NIP44Encrypt(ctx, sess.Pubkey, payload)
}

// uploadPrivate encrypts a file, stores the ciphertext as a content-addressed
// blob on the chosen destinations, and records the per-file key + metadata in the
// (NIP-44-locked by default) private list. The plaintext never leaves the daemon,
// and servers only ever see ciphertext. Requires a signer (to publish the list).
func (d *Dashboard) uploadPrivate(w http.ResponseWriter, r *http.Request, sess *session.Session, body []byte, filename, ctype string, wants func(string) bool, destFolder *folders.Folder) {
	ctx := r.Context()
	folderPath := ""
	if destFolder != nil {
		folderPath = destFolder.Path
	}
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
	names := d.serverNamesOf(ctx, sess)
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
	if d.hasDrive(ctx, sess) {
		// Drive-active: record the file as an encrypted drive node instead of the
		// legacy private list, so it shows in the drive-defined view.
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
	} else {
		entry := privatelist.PrivateEntry{
			SHA256: sha, Name: filename, Type: ctype, Size: &size,
			Encryption: &privatelist.Encryption{Algorithm: "aes-gcm", Key: keyB64, IV: ivB64},
			Servers:    stored,
			FolderPath: strings.Trim(folderPath, "/"),
			PlainSHA:   blossom.SHA256Hex(body), // ox: plaintext hash (≠ ciphertext sha)
			Dim:        imageDim(body),
		}
		if err := d.publishFileEvent(ctx, sess, entry); err != nil {
			rows = append(rows, transferRow{Label: "Private index", OK: false, Note: err.Error()})
		} else {
			rows = append([]transferRow{{Label: "Encrypted & indexed", OK: true, Note: "private"}}, rows...)
		}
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

// deleteFileEvent publishes a NIP-09 deletion for a kind:30064 file reference. A
// no-op on relays if no such event exists (e.g. the file was legacy-only), so it
// is always safe to call.
func (d *Dashboard) deleteFileEvent(ctx context.Context, sess *session.Session, sha string) error {
	addr := fmt.Sprintf("%d:%s:%s", privatelist.FileKind, sess.Pubkey, sha)
	return d.publish(ctx, sess, nostr.Event{Kind: 5, Tags: nostr.Tags{
		nostr.Tag{"a", addr},
		nostr.Tag{"k", strconv.Itoa(privatelist.FileKind)},
	}})
}

// removeFromLegacyList rewrites the legacy kind:30000 list without sha, if it's
// there. It reuses the cached decrypted list (from loadPrivate) so a delete
// doesn't hinge on a second, flaky bunker decrypt; it only falls back to a fresh
// fetch+decrypt when nothing is cached. No-op (nil) when there's no legacy list,
// it's locked, or sha isn't in it, so it composes with deleteFileEvent to cover
// both formats.
func (d *Dashboard) removeFromLegacyList(ctx context.Context, sess *session.Session, sha string) error {
	d.mu.Lock()
	cached, ok := d.legacyCache[sess.Pubkey]
	d.mu.Unlock()

	list := cached.list
	ev := cached.event
	if !ok || ev == nil {
		ev = privatelist.FetchEvent(ctx, d.pool, sess.Relays, sess.Pubkey)
		if ev == nil {
			return nil
		}
		decrypt := func(peer, ct string) (string, error) { return sess.Signer.NIP44Decrypt(ctx, peer, ct) }
		list = privatelist.Decode(ev.Content, sess.Pubkey, decrypt, sess.PassKey)
		if list.Locked {
			return nil
		}
	}
	reduced, removed := privatelist.RemoveEntry(list, sha)
	if removed == nil {
		return nil // not in the legacy list (new-format-only or already gone)
	}
	content, err := d.encryptPrivateList(ctx, sess, reduced, ev.Content)
	if err != nil {
		return err
	}
	if err := d.publish(ctx, sess, nostr.Event{Kind: privatelist.PrivateListKind, Content: content, Tags: cloneTags(ev.Tags)}); err != nil {
		return err
	}
	// Keep the cache consistent so a follow-up delete sees the reduced list.
	d.mu.Lock()
	d.legacyCache[sess.Pubkey] = legacyCacheEntry{list: reduced, event: ev, at: cached.at}
	d.mu.Unlock()
	return nil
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
