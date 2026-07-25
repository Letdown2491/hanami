package dashboard

import (
	"net/http"
	"strings"
)

// MembersAdd whitelists an npub. Owner-only: adding a member grants dashboard +
// storage access to that key.
func (d *Dashboard) MembersAdd(w http.ResponseWriter, r *http.Request) {
	if !d.requireOwner(w, r) {
		return
	}
	npub := strings.TrimSpace(r.PostFormValue("npub"))
	pk, err := d.cfg.AddMember(npub, r.PostFormValue("name"))
	if err != nil {
		http.Redirect(w, r, "/settings?p=members&e=member-add", http.StatusSeeOther)
		return
	}
	// Apply an optional starting quota (blank = unlimited, same as leaving it unset).
	if q := gbBytes(r.PostFormValue("gb")); q > 0 {
		_ = d.cfg.SetMemberQuota(pk, q)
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
	// Evict the removed member's live session(s) AND any pending bunker restore, so access
	// ends immediately and a background restore retry can't reinstall it afterwards.
	d.sessions.EvictPubkey(pk)
	http.Redirect(w, r, "/settings?p=members", http.StatusSeeOther)
}

// MembersEdit updates a member's display name and storage quota (owner-only),
// from the edit modal. The quota form value is decimal GB; 0/blank = unlimited.
func (d *Dashboard) MembersEdit(w http.ResponseWriter, r *http.Request) {
	if !d.requireOwner(w, r) {
		return
	}
	pk := strings.ToLower(strings.TrimSpace(r.PostFormValue("pubkey")))
	_ = d.cfg.SetMemberName(pk, r.PostFormValue("name"))
	_ = d.cfg.SetMemberQuota(pk, gbBytes(r.PostFormValue("gb")))
	http.Redirect(w, r, "/settings?p=members", http.StatusSeeOther)
}

// memberModalData drives the add/edit member dialog (mirrors the peer modal).
type memberModalData struct {
	Edit    bool
	Pubkey  string
	Npub    string // shortened, for display in the edit dialog header
	Name    string
	QuotaGB string
}

// ServeMemberModal renders the "add a member" dialog, or the "edit member" dialog
// when ?pubkey=<hex> names an existing non-owner member (owner-only).
func (d *Dashboard) ServeMemberModal(w http.ResponseWriter, r *http.Request) {
	sess := d.sessions.ForRequest(r)
	if sess == nil || !d.cfg.IsOwner(sess.Pubkey) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	data := memberModalData{}
	if pk := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("pubkey"))); pk != "" {
		for _, m := range d.cfg.MemberList() {
			if m.Pubkey == pk && !m.Owner {
				data = memberModalData{
					Edit: true, Pubkey: m.Pubkey, Npub: shortNpub(m.Npub),
					Name: m.Name, QuotaGB: gbString(m.Quota),
				}
				break
			}
		}
		if !data.Edit { // unknown pubkey or the owner: nothing to edit
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.settings.ExecuteTemplate(w, "member-modal", data)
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
