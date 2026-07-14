package dashboard

import (
	"net/http"
	"strconv"
	"strings"
)

// MembersAdd whitelists an npub. Owner-only: adding a member grants dashboard +
// storage access to that key.
func (d *Dashboard) MembersAdd(w http.ResponseWriter, r *http.Request) {
	if !d.requireOwner(w, r) {
		return
	}
	npub := strings.TrimSpace(r.PostFormValue("npub"))
	if err := d.cfg.AddMember(npub); err != nil {
		http.Redirect(w, r, "/settings?p=members&e=member-add", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/settings?p=members", http.StatusSeeOther)
}

// MembersRemove drops a member from the whitelist and evicts any active session
// they hold. Owner-only. mode "purge" also deletes the member's files (refcounted,
// so blobs another member also owns are kept); the default keeps their files.
func (d *Dashboard) MembersRemove(w http.ResponseWriter, r *http.Request) {
	if !d.requireOwner(w, r) {
		return
	}
	pk := strings.ToLower(strings.TrimSpace(r.PostFormValue("pubkey")))
	purge := r.PostFormValue("mode") == "purge"
	if err := d.cfg.RemoveMember(pk); err != nil {
		http.Redirect(w, r, "/settings?p=members&e=member-remove", http.StatusSeeOther)
		return
	}
	if purge {
		_, _ = d.store.ReleaseAllFor(r.Context(), pk)
		d.invalidateCache()
	}
	// Evict the removed member's live session(s) so access ends immediately.
	for _, s := range d.sessions.Sessions() {
		if s.Pubkey == pk {
			d.sessions.Disconnect(s.Token)
		}
	}
	http.Redirect(w, r, "/settings?p=members", http.StatusSeeOther)
}

// MembersQuota sets a member's storage quota (owner-only). The form value is in
// GiB; 0 (or blank) means unlimited.
func (d *Dashboard) MembersQuota(w http.ResponseWriter, r *http.Request) {
	if !d.requireOwner(w, r) {
		return
	}
	pk := strings.ToLower(strings.TrimSpace(r.PostFormValue("pubkey")))
	gib, _ := strconv.ParseFloat(strings.TrimSpace(r.PostFormValue("gib")), 64)
	if gib < 0 {
		gib = 0
	}
	_ = d.cfg.SetMemberQuota(pk, int64(gib*(1<<30)))
	http.Redirect(w, r, "/settings?p=members", http.StatusSeeOther)
}

// requireOwner redirects to /settings and reports false unless the request's
// session is the instance owner. Used to gate admin-only actions.
func (d *Dashboard) requireOwner(w http.ResponseWriter, r *http.Request) bool {
	return d.requireOwnerRedirect(w, r, "/settings")
}

// requireOwnerRedirect is requireOwner with a caller-chosen redirect target, so a
// handler can bounce a non-owner back to the specific settings pane it lives on.
func (d *Dashboard) requireOwnerRedirect(w http.ResponseWriter, r *http.Request, dest string) bool {
	sess := d.sessions.ForRequest(r)
	if sess == nil || !d.cfg.IsOwner(sess.Pubkey) {
		http.Redirect(w, r, dest, http.StatusSeeOther)
		return false
	}
	return true
}
