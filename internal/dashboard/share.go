package dashboard

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/blossom"
	"hanami/internal/folders"
	"hanami/internal/library"
	"hanami/internal/privatelist"
	"hanami/internal/privblob"
	"hanami/internal/shares"
)

// shareTarget is a file resolved for sharing: a private file carries a key (the
// server decrypts on serve), a public file carries none (served as-is).
type shareTarget struct {
	Name    string
	Mime    string
	Servers []string
	Key     string // "" for a public file
	IV      string
	Public  bool
	blocked bool // its folder's share policy forbids sharing
}

func libItem(lib library.Library, sha string) *library.Item {
	for i := range lib.Items {
		if lib.Items[i].SHA256 == sha {
			return &lib.Items[i]
		}
	}
	return nil
}

// shareTargetFromSha resolves a sha to a shareable file, private (with its
// decryption key) or public (no key). ok=false when it's neither a decryptable
// private file nor a known public blob.
func (d *Dashboard) shareTargetFromSha(folderList []folders.Folder, priv privatelist.PrivateList, lib library.Library, sha string) (shareTarget, bool) {
	if e := findPrivateEntry(priv, sha); e != nil {
		if e.Encryption == nil {
			return shareTarget{}, false
		}
		return shareTarget{
			Name: e.Name, Mime: e.Type, Servers: e.Servers,
			Key: e.Encryption.Key, IV: e.Encryption.IV,
			blocked: pathShareBlocked(folderList, e.FolderPath),
		}, true
	}
	if it := libItem(lib, sha); it != nil {
		return shareTarget{
			Name: orShort(folders.BuildNameMap(folderList)[sha], sha), Mime: it.Type, Servers: it.Servers,
			Public: true, blocked: blockedShaSet(folderList)[sha],
		}, true
	}
	return shareTarget{}, false
}

// Share links are server-mediated (docs/memory "Model P"): the owner mints a
// link and the public /s/<id> endpoint checks its policy (expiry, revoke, an
// optional recipient npub) before serving. For a private file hanami also records
// the decryption key at creation and decrypts-and-serves; a public file is served
// as-is. Server mediation is what lets a link expire or be revoked — a key handed
// straight to the recipient never could.

// shareExpiryOptions are the selectable link lifetimes (0 = never).
var shareExpiryOptions = []struct {
	Value string
	Label string
	Dur   time.Duration
}{
	{"1h", "1 hour", time.Hour},
	{"1d", "1 day", 24 * time.Hour},
	{"7d", "7 days", 7 * 24 * time.Hour},
	{"30d", "30 days", 30 * 24 * time.Hour},
	{"never", "Never", 0},
}

func shareExpiryDur(v string) (time.Duration, bool) {
	for _, o := range shareExpiryOptions {
		if o.Value == v {
			return o.Dur, true
		}
	}
	return 0, false
}

// validShareExpiry reports whether v is one of the selectable expiry presets.
func validShareExpiry(v string) bool { _, ok := shareExpiryDur(v); return ok }

// shareExpiryOptionList is the expiry presets as {Value,Label} for a <select>.
func shareExpiryOptionList() []shareOption {
	opts := make([]shareOption, len(shareExpiryOptions))
	for i, o := range shareExpiryOptions {
		opts[i] = shareOption{o.Value, o.Label}
	}
	return opts
}

// shareExpiryText renders a share's expiry for display (no "ago" suffix, this is
// time remaining, not elapsed).
func shareExpiryText(expiry int64) string {
	if expiry == 0 {
		return "never expires"
	}
	d := time.Until(time.Unix(expiry, 0))
	switch {
	case d <= 0:
		return "expired"
	case d < 90*time.Minute:
		return fmt.Sprintf("expires in %dm", int(d.Minutes()))
	case d < 36*time.Hour:
		return fmt.Sprintf("expires in %dh", int(d.Hours()))
	default:
		return fmt.Sprintf("expires in %dd", int(d.Hours()/24))
	}
}

type shareOption struct{ Value, Label string }

type shareDialogData struct {
	Action      string // form action: /app/share (file) or /app/folder-share (folder)
	TargetName  string // hidden field name: "sha" or "path"
	TargetValue string // the sha or folder path
	Title       string // display name in the heading
	Note        string // a subtitle describing what's being shared
	Options     []shareOption
	DefaultMode string // "anyone" | "npub", pre-selects the recipient picker
	DefaultExp  string // preset value pre-selected in the expiry <select>
	Back        string
}

type shareCreatedData struct {
	Link    string
	Name    string
	Expires string
	To      string
	ID      string
	Back    string
}

type shareRow struct {
	ID          string
	Name        string
	Link        string
	Kind        string // file kind for the row glyph (image/video/doc/folder)
	Audience    string // "Anyone with the link", or the recipient's profile name / short npub
	Gated       bool
	RecipientPK string // hex pubkey of a gated recipient (for /avatar?pk=)
	Expires     string
	Soon        bool   // expiring within the hour (shown in amber)
	Created     string // "2h ago"
}

// Share renders the "create a share link" dialog for a file (private or public).
func (d *Dashboard) Share(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	if !d.sharingOn() {
		opError(w, "Sharing is turned off for this instance.")
		return
	}
	sha := strings.ToLower(r.URL.Query().Get("sha"))
	folderList, priv, lib := d.cachedView(r.Context(), sess)
	tgt, ok := d.shareTargetFromSha(folderList, priv, lib, sha)
	if !ok {
		http.Error(w, "that file can't be shared", http.StatusNotFound)
		return
	}
	if tgt.blocked {
		opError(w, "This file is in a folder set to not be shared.")
		return
	}
	note := "Your server decrypts and serves this file on demand."
	if tgt.Public {
		note = "Revoking or expiring stops the link, but a public file stays reachable by anyone who already has its hash."
	}
	prefs := d.effectivePrefs(r)
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.shareDialog.Execute(w, shareDialogData{
		Action:      "/app/share",
		TargetName:  "sha",
		TargetValue: sha,
		Title:       tgt.Name,
		Note:        note,
		Options:     shareExpiryOptionList(),
		DefaultMode: prefs.ShareMode,
		DefaultExp:  prefs.ShareExp,
		Back:        backOf(r),
	})
}

// CreateShare mints a share link for a file. A private file's decryption key is
// captured now (the owner is signed in) so /s/<id> can decrypt-and-serve without
// the owner online; a public file carries no key and is served as-is.
func (d *Dashboard) CreateShare(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	if !d.sharingOn() {
		opError(w, "Sharing is turned off for this instance.")
		return
	}
	sha := strings.ToLower(r.PostFormValue("sha"))
	dur, ok := shareExpiryDur(r.PostFormValue("expiry"))
	if !ok {
		opError(w, "Pick an expiry for the link.")
		return
	}
	recipient, to, errMsg := d.shareRecipientFromForm(r)
	if errMsg != "" {
		opError(w, errMsg)
		return
	}
	folderList, priv, lib := d.cachedView(r.Context(), sess)
	tgt, ok := d.shareTargetFromSha(folderList, priv, lib, sha)
	if !ok {
		opError(w, "That file can't be shared.")
		return
	}
	if tgt.blocked {
		opError(w, "This file is in a folder set to not be shared.")
		return
	}
	now := time.Now()
	sh, err := d.shares.Create(shares.Share{
		Owner:     sess.Pubkey,
		SHA:       sha,
		Key:       tgt.Key,
		IV:        tgt.IV,
		Name:      tgt.Name,
		Mime:      tgt.Mime,
		Servers:   tgt.Servers,
		Recipient: recipient,
		Expiry:    expiryUnix(now, dur),
		Created:   now.Unix(),
	})
	if err != nil {
		opError(w, "Couldn't create the share: "+err.Error())
		return
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.shareCreated.Execute(w, shareCreatedData{
		Link:    d.shareLink(sh.ID),
		Name:    sh.Name,
		Expires: shareExpiryText(sh.Expiry),
		To:      to,
		ID:      sh.ID,
		Back:    backOf(r),
	})
}

// ManageShares renders the "Shared links" view inside the library shell (sidebar
// + chrome), with the share-link list in the main pane. serveLibrary detects the
// /shares path and swaps the grid for the shares pane, lighting the sidebar's
// Shared row, so shares is a first-class library view rather than a separate page.
func (d *Dashboard) ManageShares(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	d.serveLibrary(w, r, sess)
}

// ManageSharesPoll re-renders ONLY the shares pane, out of band, for the "a recipient
// profile is still resolving" poller. Returning a fragment (not the whole page) via an OOB
// swap of a fixed container avoids the self-referential swap that nested/duplicated the
// shell; it mirrors the Peers OOB poll. The fresh fragment carries a fresh poller only
// while recipients are still resolving, so it self-terminates.
func (d *Dashboard) ManageSharesPoll(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.library.ExecuteTemplate(w, "shares-pane-oob", struct {
		Shares        []shareRow
		SharesPending bool
	}{
		Shares:        d.activeShareRows(sess.Pubkey),
		SharesPending: d.recipientsPending(sess.Pubkey),
	})
}

// RevokeShare revokes one of the caller's shares and returns to where the revoke
// came from (the shares page, or the library when revoked from the created modal).
func (d *Dashboard) RevokeShare(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	d.shares.Revoke(r.PostFormValue("id"), sess.Pubkey)
	redirectHelm(w, backOf(r))
}

// activeShareCount is the number of the owner's live (non-expired, non-revoked) share
// links, for the "Shared" sidebar badge. A small local query per render (shares change
// rarely), matching the Active(now) filter the Shared pane itself uses.
func (d *Dashboard) activeShareCount(owner string) int {
	now := time.Now()
	n := 0
	for _, sh := range d.shares.List(owner) {
		if sh.Active(now) {
			n++
		}
	}
	return n
}

func (d *Dashboard) activeShareRows(owner string) []shareRow {
	now := time.Now()
	var rows []shareRow
	for _, sh := range d.shares.List(owner) {
		if !sh.Active(now) {
			continue
		}
		// Audience: a bearer link reads "Anyone with the link"; a gated link names
		// the recipient. Prefer their kind:0 profile name (fetched via their own
		// NIP-65 relays), falling back to a short npub until that fetch lands.
		audience, gated, recipient := "Anyone with the link", false, ""
		if sh.Recipient != "" {
			gated, recipient = true, sh.Recipient
			if np, err := nip19.EncodePublicKey(sh.Recipient); err == nil {
				audience = shortNpub(np)
			}
			if name := strings.TrimSpace(d.profileForPubkey(sh.Recipient).Name); name != "" {
				audience = name
			}
		}
		created := "just now"
		if sh.Created > 0 {
			created = humanAgo(time.Since(time.Unix(sh.Created, 0)))
		}
		kind, _ := kindAndExt(sh.Mime, sh.Name)
		if sh.IsFolder() {
			kind = "folder"
		}
		rows = append(rows, shareRow{
			ID:          sh.ID,
			Name:        sh.Name,
			Link:        d.shareLink(sh.ID),
			Kind:        kind,
			Audience:    audience,
			Gated:       gated,
			RecipientPK: recipient,
			Expires:     shareExpiryText(sh.Expiry),
			Soon:        sh.Expiry > 0 && time.Until(time.Unix(sh.Expiry, 0)) < time.Hour,
			Created:     created,
		})
	}
	return rows
}

// recipientsPending reports whether any active gated share has a recipient whose
// kind:0 profile hasn't finished resolving yet, so the Shared links page can
// self-refresh once (and stop) instead of making the owner reload for the name
// and avatar to appear.
func (d *Dashboard) recipientsPending(owner string) bool {
	now := time.Now()
	d.profileMu.Lock()
	defer d.profileMu.Unlock()
	for _, sh := range d.shares.List(owner) {
		if sh.Recipient == "" || !sh.Active(now) {
			continue
		}
		if !d.profiles[sh.Recipient].ok {
			return true
		}
	}
	return false
}

// shareRecipientFromForm reads the recipient picker: "anyone" is a bearer link
// (recipient ""), "npub" gates the share to one pubkey. Returns the hex recipient,
// a human "to" label, and a non-empty error message on bad input.
func (d *Dashboard) shareRecipientFromForm(r *http.Request) (recipient, to, errMsg string) {
	if r.PostFormValue("mode") != "npub" {
		return "", "Anyone with the link", ""
	}
	npub := strings.TrimSpace(r.PostFormValue("npub"))
	if npub == "" {
		return "", "", "Enter the npub to share with, or choose “Anyone with the link”."
	}
	prefix, val, err := nip19.Decode(npub)
	if err != nil || prefix != "npub" {
		return "", "", "That doesn't look like a valid npub."
	}
	pk, _ := val.(string)
	// Warm the recipient's profile now (via their NIP-65 relays) so their name and
	// avatar are usually resolved by the time the owner opens Shared links.
	d.profileForPubkey(pk)
	return pk, "Only " + shortNpub(npub), ""
}

// isShareRecipient reports whether pk is the recipient of one of owner's active
// shares. Gates /avatar?pk= so it only resolves avatars the owner already shared
// to, never arbitrary keys.
func (d *Dashboard) isShareRecipient(owner, pk string) bool {
	if pk == "" {
		return false
	}
	now := time.Now()
	for _, sh := range d.shares.List(owner) {
		if sh.Recipient == pk && sh.Active(now) {
			return true
		}
	}
	return false
}

func (d *Dashboard) shareLink(id string) string {
	return strings.TrimRight(d.cfg.ServiceURL, "/") + "/s/" + id
}

// ShareRoute is the public share surface: /s/<id> (a landing page) and
// /s/<id>/raw (the decrypted bytes). No session, the link's id is the capability.
func (d *Dashboard) ShareRoute(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/s/")
	// A folder share serves each file at /s/<id>/f/<sha>[/raw].
	if id, after, ok := strings.Cut(rest, "/f/"); ok {
		d.shareFile(w, r, id, strings.TrimSuffix(after, "/raw"))
		return
	}
	if id, ok := strings.CutSuffix(rest, "/raw"); ok {
		d.shareRaw(w, r, id)
		return
	}
	if id, ok := strings.CutSuffix(rest, "/challenge"); ok {
		d.shareChallenge(w, r, id)
		return
	}
	if id, ok := strings.CutSuffix(rest, "/verify"); ok {
		d.shareVerify(w, r, id)
		return
	}
	d.shareLanding(w, r, strings.TrimSuffix(rest, "/"))
}

// liveShare fetches a share and confirms it can currently be served: it exists,
// isn't revoked or expired, and the sharing master switch is on. The recipient
// (npub) gate is checked separately by the caller.
func (d *Dashboard) liveShare(id string) (shares.Share, bool) {
	sh, ok := d.shares.Get(id)
	if !ok || !sh.Active(time.Now()) || !d.sharingOn() {
		return shares.Share{}, false
	}
	return sh, true
}

// serveShareBytes fetches a share's blob (decrypting when key != "", i.e. a
// private file) and serves it no-store. Shared by the single-file and per-
// folder-file surfaces.
func (d *Dashboard) serveShareBytes(w http.ResponseWriter, r *http.Request, servers []string, sha, key, iv, name string) {
	// This path is reachable unauthenticated (a public share link), and it buffers
	// the whole blob (up to 512 MiB) plus a decrypted copy. Gate the buffering
	// fetch + decrypt through the ingest limiter so a burst of concurrent share
	// fetches can't each hold a full blob in memory and OOM the daemon; release
	// before the (possibly slow) client stream so a slow reader can't hold a slot.
	// Streaming fast-path: a segmented private file (key set, no stored iv) held in
	// the local store streams straight to the response with bounded memory + Range,
	// so sharing a multi-GB private file doesn't buffer the whole plaintext. The
	// plaintext size is derived from the stored ciphertext length.
	if key != "" && iv == "" && d.store.Has(sha) {
		if rs, lerr := d.store.LoadBlob(r.Context(), sha, ""); lerr == nil {
			k, kerr := base64.StdEncoding.DecodeString(key)
			var sr *privblob.SegmentReader
			if kerr == nil {
				ctSize, serr := rs.Seek(0, io.SeekEnd)
				if serr == nil {
					_, serr = rs.Seek(0, io.SeekStart)
				}
				if serr == nil {
					sr, kerr = privblob.NewSegmentReader(rs, k, privblob.PlainSizeFromCiphertext(ctSize))
				} else {
					kerr = serr
				}
			}
			if kerr == nil {
				w.Header().Set("cache-control", "private, no-store")
				serveBlobSafely(w, r, name, sr)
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

	// Fallback: legacy whole-file, remote-only, or public share. Buffered fetch +
	// decrypt, bounded by the ingest limiter.
	if !d.readFetch.acquire(r.Context()) {
		return
	}
	data, err := blossom.FetchBlob(r.Context(), d.store, servers, sha)
	if err != nil {
		d.readFetch.release()
		http.Error(w, "file unavailable", http.StatusNotFound)
		return
	}
	if key != "" {
		// Dual-format: a stored iv (blobNonce) is the legacy whole-file GCM format;
		// its absence is the segmented AEAD (derived nonces) that new uploads write.
		if iv != "" {
			data, err = privblob.DecryptWholeFileB64(key, iv, data)
		} else {
			data, err = privblob.DecryptB64(key, data)
		}
		if err != nil {
			d.readFetch.release()
			http.Error(w, "could not decrypt the file", http.StatusInternalServerError)
			return
		}
	}
	d.readFetch.release()
	w.Header().Set("cache-control", "private, no-store")
	serveBlobSafely(w, r, name, bytes.NewReader(data))
}

// expiryUnix converts a lifetime to an absolute unix expiry (0 = never).
func expiryUnix(now time.Time, dur time.Duration) int64 {
	if dur <= 0 {
		return 0
	}
	return now.Add(dur).Unix()
}

func (d *Dashboard) shareLanding(w http.ResponseWriter, r *http.Request, id string) {
	w.Header().Set("content-type", "text/html; charset=utf-8")
	sh, ok := d.liveShare(id)
	if !ok {
		w.WriteHeader(http.StatusGone)
		_ = d.shareGone.Execute(w, struct{ Theme string }{themeAttr(r)})
		return
	}
	// An npub-gated share shows a sign-in page until the visitor proves they're
	// the recipient.
	if !d.shareViewerOK(r, sh.Recipient) {
		_ = d.shareAuth.Execute(w, struct{ ID, Theme, Err string }{ID: id, Theme: themeAttr(r), Err: r.URL.Query().Get("e")})
		return
	}
	if sh.IsFolder() {
		d.shareFolderLanding(w, r, id, sh)
		return
	}
	_ = d.shareView.Execute(w, struct {
		Name, Raw, Kind, Expires, Theme string
	}{Name: sh.Name, Raw: "/s/" + id + "/raw", Kind: shareMediaKind(sh.Mime), Expires: shareExpiryText(sh.Expiry), Theme: themeAttr(r)})
}

func (d *Dashboard) shareRaw(w http.ResponseWriter, r *http.Request, id string) {
	sh, ok := d.liveShare(id)
	if !ok {
		http.Error(w, "link expired or not found", http.StatusGone)
		return
	}
	if !d.shareViewerOK(r, sh.Recipient) {
		http.Error(w, "sign in to view this share", http.StatusForbidden)
		return
	}
	d.serveShareBytes(w, r, sh.Servers, sh.SHA, sh.Key, sh.IV, sh.Name)
}

// shareMediaKind maps a MIME type to the landing page's preview kind.
func shareMediaKind(mime string) string {
	base := strings.ToLower(strings.TrimSpace(mime))
	if i := strings.IndexByte(base, ';'); i >= 0 {
		base = base[:i]
	}
	switch {
	case strings.HasPrefix(base, "image/"):
		return "image"
	case strings.HasPrefix(base, "video/"):
		return "video"
	case strings.HasPrefix(base, "audio/"):
		return "audio"
	case base == "application/pdf":
		return "pdf"
	}
	return "other"
}
