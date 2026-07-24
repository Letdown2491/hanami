package dashboard

import (
	"bytes"
	"image/jpeg"
	"net/http"
	"path/filepath"
	"strings"

	"hanami/internal/blossom"
)

// wallpaperMax is the longest-edge cap for the cached desktop wallpaper. Big
// enough to look crisp behind the window on a large display, small enough that
// serving it never rivals the raw original.
const wallpaperMax = 2560

func (d *Dashboard) wallpaperPath(sha string) string {
	return filepath.Join(d.cfg.DataDir, "wallpapers", sha+".jpg")
}

// Wallpaper serves the downscaled, metadata-stripped desktop image behind the
// window. Like Thumb it fetches the blob local-first then heals across the
// session's servers (the browser never contacts a remote host), resizes it, and
// caches the JPEG on disk. Content-addressed, so it caches hard. Non-images 415.
func (d *Dashboard) Wallpaper(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	sha := strings.ToLower(r.URL.Query().Get("sha"))
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	// Immutable: the bytes are pinned by their hash, so a long cache is safe.
	w.Header().Set("cache-control", "private, max-age=604800, immutable")

	cp := d.wallpaperPath(sha)
	if servedFromCache(w, r, cp, sha+".jpg") {
		return
	}
	// Bound concurrent decodes (see Thumb): a full-resolution source bitmap is up
	// to ~160 MB at the 40 MP cap, so cap how many run at once or a burst of large
	// wallpaper requests could OOM the daemon. The output JPEG is small, so holding
	// the slot through the cache-write + serve is cheap.
	if !d.readFetch.acquire(r.Context()) {
		return
	}
	defer d.readFetch.release()
	data, err := blossom.FetchBlob(r.Context(), d.store, sess.Servers, sha, sess.Signer)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	src, err := decodeImageCapped(data)
	if err != nil {
		http.Error(w, "not an image", http.StatusUnsupportedMediaType)
		return
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, resizeToFit(src, wallpaperMax), &jpeg.Options{Quality: 88}); err != nil {
		http.Error(w, "encode failed", http.StatusInternalServerError)
		return
	}
	cacheAndServe(w, r, cp, sha+".jpg", buf.Bytes())
}

// SetWallpaper records an image as the desktop wallpaper (per-browser, in the
// prefs cookie), then reloads the view the request came from so it applies at
// once. The sha is only validated for shape; the /wallpaper endpoint refuses a
// non-image, so a bad choice simply shows no background.
func (d *Dashboard) SetWallpaper(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}
	if d.sessions.ForRequest(r) == nil {
		http.Error(w, "sign in", http.StatusUnauthorized)
		return
	}
	sha := strings.ToLower(r.PostFormValue("sha"))
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	d.prefsCache.writeSynced(w, r, func(p uiPrefs) uiPrefs { p.Wallpaper = sha; return p })
	wallpaperRedirect(w, r)
}

// ClearWallpaper removes the desktop wallpaper and reloads the view.
func (d *Dashboard) ClearWallpaper(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}
	if d.sessions.ForRequest(r) == nil {
		http.Error(w, "sign in", http.StatusUnauthorized)
		return
	}
	d.prefsCache.writeSynced(w, r, func(p uiPrefs) uiPrefs { p.Wallpaper = ""; return p })
	wallpaperRedirect(w, r)
}

// wallpaperRedirect returns the user to the view they acted from. The image menu
// posts over helm (H-Redirect reloads the page so the new backdrop applies); the
// settings form is a plain post and needs a real 303.
func wallpaperRedirect(w http.ResponseWriter, r *http.Request) {
	to := backOf(r)
	if r.Header.Get("H-Request") == "true" {
		redirectHelm(w, to)
		return
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}
