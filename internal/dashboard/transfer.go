package dashboard

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	khatrublossom "github.com/fiatjaf/khatru/blossom"
	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/blossom"
	"hanami/internal/folders"
	"hanami/internal/library"
	"hanami/internal/session"
)

// transferRow is one destination in the Copy picker or a per-target result line
// shared by Copy and Upload (both fan a blob out to servers).
type transferRow struct {
	Value string // picker checkbox value: a server URL or localTarget
	Label string
	Has   bool   // picker: the destination already holds it
	OK    bool   // result: succeeded
	Note  string // result: "copied" / "already here" / an error
}

type transferData struct {
	Title       string
	Sha         string
	Rows        []transferRow
	Picker      bool   // true = choose-destinations form; false = per-target results
	RefreshHref string // when set (after an upload), the result modal refreshes the grid + counts on load
	Uploaded    bool   // true only on a first-upload result, so the modal can teach the next step (share/organize)
}

// uploadRefreshHref builds the page-1 partial URL for the view the upload came
// from (its "back" field), so the result modal can refresh the grid + counts in
// place once it appears, showing the newly-uploaded file.
func uploadRefreshHref(r *http.Request) string {
	back := backOf(r)
	if strings.Contains(back, "?") {
		return back + "&partial=1"
	}
	return back + "?partial=1"
}

// viewPartialHref builds the page-1 partial URL for the view whose context (path/
// server/kind/…) is on the request (query on GET, form on POST). Used to refresh
// the grid + counts after a copy, where the file didn't move but its copy-count
// and the destination server's tally changed.
func viewPartialHref(r *http.Request) string {
	q := url.Values{}
	for _, k := range []string{"path", "server", "kind", "q", "view", "sort", "dir"} {
		if v := r.FormValue(k); v != "" {
			q.Set(k, v)
		}
	}
	q.Set("partial", "1")
	return "/?" + q.Encode()
}

// Copy renders the "Copy to servers" picker: each server + the built-in store
// with its current status (has it / missing), the missing ones pre-checked.
func (d *Dashboard) Copy(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "copy")
	if !ok {
		return
	}
	sha := strings.ToLower(r.URL.Query().Get("sha"))
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	folderList, _, lib := d.cachedView(r.Context(), sess)
	lib = d.withUnindexed(r.Context(), sess, lib) // a loose blob is mirrorable too
	have, local := d.placementOf(sess.Pubkey, lib, sha)
	name := orShort(folders.BuildNameMap(folderList)[sha], sha)

	names := d.serverNamesOf(r)
	var rows []transferRow
	if d.cfg.IsMember(sess.Pubkey) {
		rows = append(rows, transferRow{Value: localTarget, Label: "This server", Has: local})
	}
	// remoteServers folds out the instance's own service_url (when it's in the user's
	// NIP-65 list), so the picker never offers "copy to This server" a second time as a
	// remote target. It's already "This server" above.
	for _, srv := range d.remoteServers(sess.Servers) {
		rows = append(rows, transferRow{Value: srv, Label: serverLabel(names, srv), Has: slices.Contains(have, srv)})
	}

	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.transferModal.Execute(w, transferData{Title: "Copy “" + name + "”", Sha: sha, Rows: rows, Picker: true, RefreshHref: viewPartialHref(r)})
}

// Mirror copies a blob to the chosen destinations (BUD-04 for servers; an
// in-process pull for the built-in store), then renders per-target results in
// the same modal, no full-page navigation.
func (d *Dashboard) Mirror(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "copy")
	if !ok {
		return
	}
	if d.refuseWhenImporting(w, sess) {
		return
	}
	// Copying into the built-in store fetches the whole blob into memory; cap it. Uses the
	// read-fetch limiter (not the upload one) so a slow/black-hole source can't starve
	// browser uploads (the fetch is network-bound and the source is member-controlled).
	if !d.readFetch.acquire(r.Context()) {
		return
	}
	defer d.readFetch.release()
	sha := strings.ToLower(r.PostFormValue("sha"))
	if sha == "" {
		sha = strings.ToLower(r.URL.Query().Get("sha"))
	}
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	folderList, _, lib := d.cachedView(ctx, sess)
	lib = d.withUnindexed(ctx, sess, lib) // a loose blob is mirrorable too
	have, local := d.placementOf(sess.Pubkey, lib, sha)
	var typ string
	for _, it := range lib.Items {
		if it.SHA256 == sha {
			typ = it.Type
			break
		}
	}
	name := orShort(folders.BuildNameMap(folderList)[sha], sha)

	sel := map[string]bool{}
	for _, t := range r.PostForm["target"] {
		sel[t] = true
	}
	names := d.serverNamesOf(r)

	var rows []transferRow
	if d.cfg.IsMember(sess.Pubkey) && sel[localTarget] {
		switch {
		case local:
			rows = append(rows, transferRow{Label: "This server", OK: true, Note: "already here"})
		default:
			data, err := blossom.FetchBlob(ctx, d.store, have, sha, sess.Signer)
			if err == nil {
				err = d.keepLocal(ctx, sess.Pubkey, sha, "", typ, data)
			}
			rows = append(rows, transferRow{Label: "This server", OK: err == nil, Note: okNote(err, "copied")})
		}
	}
	for _, srv := range sess.Servers {
		if !sel[srv] {
			continue
		}
		if slices.Contains(have, srv) {
			rows = append(rows, transferRow{Label: serverLabel(names, srv), OK: true, Note: "already here"})
			continue
		}
		err := d.replicateTo(ctx, sess, srv, sha, typ, have)
		rows = append(rows, transferRow{Label: serverLabel(names, srv), OK: err == nil, Note: okNote(err, "copied")})
	}
	if len(rows) == 0 {
		rows = append(rows, transferRow{Label: "Nothing selected", OK: true, Note: "no changes"})
	}
	d.invalidateCacheFor(sess.Pubkey)

	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.transferModal.Execute(w, transferData{Title: "Copy “" + name + "”", Sha: sha, Rows: rows, Picker: false, RefreshHref: r.PostFormValue("refresh")})
}

// replicateTo makes a real, HEAD-verified copy of a blob onto target. It first
// tries the cheap BUD-04 mirror (target pulls from a source URL it can reach),
// then verifies with HEAD, because many servers 200 a /mirror request without
// ever storing the blob (and /list can under-report a blob that IS there). If it
// hasn't landed, it falls back to fetching the bytes and doing a full BUD-02
// upload, then verifies again. Returns nil only when a HEAD confirms the blob is
// actually retrievable from target, so callers never report a copy that lied.
func (d *Dashboard) replicateTo(ctx context.Context, sess *session.Session, target, sha, typ string, sources []string) error {
	// Already present? HEAD is the source of truth (some servers don't /list it).
	if present, _, err := blossom.HasBlob(ctx, target, sha); err == nil {
		d.verified.record(sess.Pubkey, sha, target, present)
		if present {
			return nil
		}
	}
	// Cheap path: ask the target to pull from a source it can reach.
	src := trimSlash(d.cfg.ServiceURL) + "/" + sha
	if len(sources) > 0 {
		src = trimSlash(sources[0]) + "/" + sha
	}
	_ = blossom.Mirror(ctx, target, src, sha, sess.Signer)
	if present, _, err := blossom.HasBlob(ctx, target, sha); err == nil {
		d.verified.record(sess.Pubkey, sha, target, present)
		if present {
			return nil
		}
	}
	// Fallback: push the bytes ourselves (local store first, then the sources).
	data, err := blossom.FetchBlob(ctx, d.store, sources, sha, sess.Signer)
	if err != nil {
		return errNotStored
	}
	if _, err := blossom.Upload(ctx, target, data, typ, sess.Signer); err != nil {
		return err
	}
	if present, _, err := blossom.HasBlob(ctx, target, sha); err == nil {
		d.verified.record(sess.Pubkey, sha, target, present)
		if !present {
			return errNotStored
		}
	}
	return nil
}

var errNotStored = errors.New("server accepted the copy but the blob isn't retrievable")

// errQuotaExceeded is returned by keepLocal when storing would push the member
// past their quota. Its message is user-facing (surfaced via okNote).
var errQuotaExceeded = errors.New("storage quota exceeded")

// reserveQuota atomically checks pubkey's quota against committed usage PLUS the bytes
// other in-flight uploads have already reserved, and, if there's room, reserves addBytes
// and returns a release to call once the write commits or fails. Holding quotaMu across
// the check-and-reserve closes the check-then-write race a bare OverQuota read left open
// (two concurrent uploads each reading the same pre-burst usage and both passing). The
// Every path that stores bytes funnels through here, the wire /upload included.
// release is idempotent.
//
// quotaReject answers "would storing addBytes for pubkey be refused?" by asking
// the SAME two questions keepLocal will ask, without committing anything: the
// atomic member reservation (taken and immediately released) and the aggregate
// peer-backup ceiling. Both the BUD-06 pre-flight and the pre-body reject use it
// so a client is never told 413 for an upload the real path would then accept,
// which matters because hanami's own client treats a HEAD 413 as final and
// abandons the upload. sha is a client-declared hash used only for dedup credit
// (re-storing a blob you already own is free); pass "" when none is known, and
// treat a rejection as advisory, since without it an owned-blob re-upload looks
// like new bytes.
func (d *Dashboard) quotaReject(pubkey, sha string, addBytes int64) (string, int) {
	ok, release := d.reserveQuota(pubkey, sha, addBytes)
	if !ok {
		return "storage quota exceeded", http.StatusRequestEntityTooLarge
	}
	release()
	if !d.cfg.IsMember(pubkey) && !d.store.Has(sha) &&
		d.store.OverPeerBackupTotal(d.cfg.PeerPubkeys(), d.cfg.PeerBackupTotal, addBytes) {
		return "aggregate peer-backup storage is full", http.StatusRequestEntityTooLarge
	}
	return "", 0
}

func (d *Dashboard) reserveQuota(pubkey, sha string, addBytes int64) (bool, func()) {
	noop := func() {}
	quota := d.cfg.QuotaFor(pubkey)
	if quota <= 0 { // unlimited
		return true, noop
	}
	d.quotaMu.Lock()
	defer d.quotaMu.Unlock()
	if d.store.IsOwner(sha, pubkey) { // re-storing an already-owned blob adds nothing
		return true, noop
	}
	used, err := d.store.UsedBytes(pubkey)
	if err != nil {
		return false, noop // fail closed: can't confirm usage, don't grant more
	}
	if used+d.reservedBytes[pubkey]+addBytes > quota {
		return false, noop
	}
	d.reservedBytes[pubkey] += addBytes
	var once sync.Once
	return true, func() {
		once.Do(func() {
			d.quotaMu.Lock()
			d.reservedBytes[pubkey] -= addBytes
			if d.reservedBytes[pubkey] <= 0 {
				delete(d.reservedBytes, pubkey)
			}
			d.quotaMu.Unlock()
		})
	}
}

// keepLocal stores body on the built-in server under sha and records pubkey as an
// owner, enforcing the member's quota first. It is the single funnel every
// dashboard path that writes to the built-in store uses (upload, private upload,
// copy, mirror, bulk copy), so quota + ownership stay in lockstep. Callers gate on
// membership + destination selection before calling.
func (d *Dashboard) keepLocal(ctx context.Context, pubkey, sha, ext, ctype string, body []byte) error {
	// Select the right quota for the principal. Most callers pass a member's key
	// (their own upload/copy), but /mirror also funnels an authorized PEER's node
	// key through here, and MemberQuota returns 0 (unlimited) for a non-member, so
	// a peer would otherwise bypass its backup quota entirely. Mirror the wire
	// /upload path: members use MemberQuota, peers use PeerQuotaFor.
	// Reserve the member's quota atomically against in-flight uploads (closes the
	// check-then-write race); the reservation is released once Put has committed the row
	// (which then counts in committed usage) or failed.
	ok, release := d.reserveQuota(pubkey, sha, int64(len(body)))
	if !ok {
		return errQuotaExceeded
	}
	defer release()
	// Aggregate peer-backup ceiling for a peer storing NEW bytes (an existing blob
	// is already counted, so re-mirroring it adds nothing). Matches the wire path.
	if !d.cfg.IsMember(pubkey) && !d.store.Has(sha) &&
		d.store.OverPeerBackupTotal(d.cfg.PeerPubkeys(), d.cfg.PeerBackupTotal, int64(len(body))) {
		return errQuotaExceeded
	}
	// Put is the race-safe write-then-record (guards against a concurrent
	// orphan-delete leaving a row with no bytes).
	return d.store.Put(ctx, khatrublossom.BlobDescriptor{
		URL:      d.cfg.ServiceURL + "/" + sha,
		SHA256:   sha,
		Size:     len(body),
		Type:     ctype,
		Uploaded: nostr.Now(),
	}, pubkey, ext, body)
}

// placementOf returns the servers holding sha and whether the built-in store
// does, correcting the /list set with HEAD-verified truth.
func (d *Dashboard) placementOf(pubkey string, lib library.Library, sha string) (have []string, local bool) {
	for _, it := range lib.Items {
		if it.SHA256 == sha {
			return d.verified.correctedServers(pubkey, sha, it.Servers), it.Local
		}
	}
	return d.verified.correctedServers(pubkey, sha, nil), false
}

func okNote(err error, ok string) string {
	if err != nil {
		return err.Error()
	}
	return ok
}
