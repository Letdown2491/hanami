package dashboard

import (
	"encoding/json"
	"net/http"
	"net/url"

	"hanami/internal/drive"
)

// pinRef is one pinned favorite: a file (by sha256) or a folder (by its Identifier,
// the stable drive node id in drive mode). Ordered newest-first.
type pinRef struct {
	Kind string `json:"kind"` // "file" | "folder"
	ID   string `json:"id"`
}

// pinsDoc is the hanami/pins payload: the ordered pin list.
type pinsDoc struct {
	Items []pinRef `json:"items"`
}

// pinsCookie is the device-local cache of the pin list (url-encoded JSON), the source
// when sync is off and the instant fallback while hanami/pins hydrates.
const pinsCookie = "hanami_pins"

func readPinsCookie(r *http.Request) []pinRef {
	c, err := r.Cookie(pinsCookie)
	if err != nil {
		return nil
	}
	s, err := url.QueryUnescape(c.Value)
	if err != nil {
		return nil
	}
	var pins []pinRef
	if json.Unmarshal([]byte(s), &pins) != nil {
		return nil
	}
	return pins
}

func writePinsCookie(w http.ResponseWriter, pins []pinRef) {
	b, err := json.Marshal(pins)
	if err != nil {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: pinsCookie, Value: url.QueryEscape(string(b)), Path: "/",
		MaxAge: 365 * 24 * 60 * 60, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

// effectivePins resolves the pin list: the hydrated hanami/pins when sync is on, else
// the local cookie (also the instant fallback while cold). See appdataCache.
func (d *Dashboard) effectivePins(r *http.Request) []pinRef {
	return d.pinsCache.effective(r)
}

// TogglePin pins or unpins a file (by sha) or folder (by Identifier), then reloads the
// current view. The toggle is applied cold-safely to the authoritative pin list (not a
// stale cookie), so a fresh device can't wipe pins another device synced.
func (d *Dashboard) TogglePin(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	kind, id := r.PostFormValue("kind"), r.PostFormValue("id")
	if (kind != "file" && kind != "folder") || id == "" {
		http.Error(w, "bad pin", http.StatusBadRequest)
		return
	}
	// Adopt-on-pin: pinning an unindexed file pulls it into the drive too. A private
	// ciphertext (octet-stream) can't be made a public node, so skip the pin entirely
	// rather than create a ghost pin to a blob with no drive node (invisible in the
	// Pinned view and uncounted). Only runs when ADDING a pin to an unindexed file.
	if kind == "file" && !isPinned(d.effectivePins(r), kind, id) {
		if it := d.unindexedItem(r.Context(), sess, id); it != nil {
			if _, ok := d.adoptItem(r.Context(), sess, *it, "", drive.Root); !ok {
				http.Redirect(w, r, backOf(r), http.StatusSeeOther)
				return
			}
		}
	}
	d.pinsCache.writeSynced(w, r, func(cur []pinRef) []pinRef { return togglePin(cur, kind, id) })
	http.Redirect(w, r, backOf(r), http.StatusSeeOther)
}

// isPinned reports whether a (kind, id) is in the pin list.
func isPinned(pins []pinRef, kind, id string) bool {
	for _, p := range pins {
		if p.Kind == kind && p.ID == id {
			return true
		}
	}
	return false
}

// togglePin adds a pin (newest-first) or removes it if already present, returning the
// new list.
func togglePin(pins []pinRef, kind, id string) []pinRef {
	out := make([]pinRef, 0, len(pins)+1)
	found := false
	for _, p := range pins {
		if p.Kind == kind && p.ID == id {
			found = true
			continue // drop it (unpin)
		}
		out = append(out, p)
	}
	if found {
		return out
	}
	return append([]pinRef{{Kind: kind, ID: id}}, out...) // prepend (pin)
}
