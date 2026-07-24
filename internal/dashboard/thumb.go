package dashboard

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif" // register decoders
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // register webp decoder

	"hanami/internal/blossom"
	"hanami/internal/session"
)

const thumbMax = 256 // longest edge, px

// maxImagePixels bounds a full image decode. A few-KB file can declare enormous
// dimensions (e.g. 30000×30000 → ~3.6 GB RGBA), a decompression bomb. We read
// the header first (DecodeConfig) and refuse anything above this before
// allocating the pixel buffer.
const maxImagePixels = 40_000_000 // 40 megapixels

// decodeImageCapped decodes an image only after confirming its declared
// dimensions are sane, so attacker-controlled bytes can't OOM the daemon.
func decodeImageCapped(data []byte) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		return nil, fmt.Errorf("image dimensions too large: %dx%d", cfg.Width, cfg.Height)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	return img, err
}

func (d *Dashboard) thumbPath(sha string) string {
	return filepath.Join(d.cfg.DataDir, "thumbs", sha+".jpg")
}

// looksLikeSVG reports whether data is (or starts as) an SVG document: XML with an
// <svg> element near the start. Sniffed from the bytes (not a declared type), so a
// mislabeled file is judged by its actual content. Used to serve SVGs as inline
// images rather than push them through the raster thumbnailer, which can't decode them.
func looksLikeSVG(data []byte) bool {
	n := len(data)
	if n > 1024 {
		n = 1024
	}
	return bytes.Contains(bytes.ToLower(data[:n]), []byte("<svg"))
}

// serveSVG streams an SVG for inline <img> rendering. SVG is XML and can carry active
// content (scripts, external references), so it goes out as image/svg+xml under a strict
// CSP + sandbox that renders the vector art but neuters scripts and external loads,
// safe both inside an <img> and if the URL is opened directly. Only the thumbnail /
// preview paths use this; the wire download path stays octet-stream (the F10 XSS guard).
func serveSVG(w http.ResponseWriter, data []byte) {
	w.Header().Set("content-type", "image/svg+xml")
	w.Header().Set("content-security-policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	w.Header().Set("x-content-type-options", "nosniff")
	w.Header().Set("cache-control", "private, max-age=3600")
	_, _ = w.Write(data)
}

// ClearThumbCache deletes the on-disk thumbnail cache (regenerated on demand).
func (d *Dashboard) ClearThumbCache(w http.ResponseWriter, r *http.Request) {
	// The thumbnail cache is shared instance state: owner-only.
	if !d.requireOwnerRedirect(w, r, "/settings?p=storage") {
		return
	}
	_ = os.RemoveAll(filepath.Join(d.cfg.DataDir, "thumbs"))
	http.Redirect(w, r, "/settings?p=storage", http.StatusSeeOther)
}

// Thumb serves a small JPEG preview of a public blob. It fetches the blob,
// local store first, otherwise healing across the session's servers, so the
// browser never contacts a remote host (no IP/referrer leak), resizes it, and
// caches the result on disk. Non-images 415.
func (d *Dashboard) Thumb(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	sha := strings.ToLower(r.URL.Query().Get("sha"))
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	w.Header().Set("cache-control", "private, max-age=86400")

	if r.URL.Query().Get("p") == "1" {
		// Private per-owner video poster: served only to a member whose private list
		// holds this sha, from their own cache path. Never generated here (the blob
		// is ciphertext); it exists only if the client captured and uploaded one.
		if !d.ownsPrivate(r.Context(), sess, sha) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if servedFromCache(w, r, d.privateThumbPath(sess.Pubkey, sha), sha+".jpg") {
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	// A shared, server-generated image thumbnail (deterministic from the bytes, so
	// sharing the cache slot by hash is safe).
	cp := d.thumbPath(sha)
	if servedFromCache(w, r, cp, sha+".jpg") {
		return
	}
	// A client-captured video poster is cached per-owner (see ThumbPut), so a member
	// only ever sees the poster they captured for a public video, never one another
	// member seeded into a shared slot.
	if servedFromCache(w, r, d.privateThumbPath(sess.Pubkey, sha), sha+".jpg") {
		return
	}
	// Bound concurrent decodes. A full-resolution bitmap is up to ~160 MB at the
	// 40 MP cap, and the fetched blob is buffered on top; without a limit a burst
	// of distinct large-image thumbnail requests would each allocate that at once
	// and OOM the daemon. Uses the read-fetch limiter (separate from uploads) so a
	// slow remote fetch behind a thumbnail can't starve browser uploads; a queued
	// caller that gives up cancels its context and takes nothing. The produced JPEG is
	// tiny, so holding the slot through the (fast) cache-write + serve is cheap.
	if !d.readFetch.acquire(r.Context()) {
		return
	}
	defer d.readFetch.release()
	data, err := blossom.FetchBlob(r.Context(), d.store, sess.Servers, sha, sess.Signer)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	// SVG isn't a raster format, so the decoder below can't read it. Serve it inline as
	// an image instead, under a strict CSP so any embedded script/external ref is inert.
	if looksLikeSVG(data) {
		serveSVG(w, data)
		return
	}
	src, err := decodeImageCapped(data)
	if err != nil {
		http.Error(w, "not an image", http.StatusUnsupportedMediaType)
		return
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, resizeToFit(src, thumbMax), &jpeg.Options{Quality: 82}); err != nil {
		http.Error(w, "encode failed", http.StatusInternalServerError)
		return
	}
	cacheAndServe(w, r, cp, sha+".jpg", buf.Bytes())
}

// --- video posters -----------------------------------------------------------
//
// Server-side video decoding would need ffmpeg or a CGo lib, breaking the pure-Go
// single static binary. The browser already decodes a video to play it, so the
// client-side capture script grabs a frame and POSTs the JPEG to ThumbPut, which
// caches it exactly like an image thumbnail. Posters are never uploaded to a
// Blossom server. Because a poster is client-supplied (not deterministic from the
// bytes), every poster, public or private, is cached under a per-owner path and
// served only back to that member, so one member can't seed a misleading poster
// into another's view of a public video they both hold. (Level 1: plaintext on the
// daemon's own disk, consistent with how private files are decrypted and served.)

const maxPosterBytes = 2 << 20 // cap an uploaded poster before decode + normalize

// privateThumbPath is the per-owner cache path for a private video's poster.
func (d *Dashboard) privateThumbPath(pubkey, sha string) string {
	return filepath.Join(d.cfg.DataDir, "thumbs", "priv", pubkey, sha+".jpg")
}

// fileExists reports whether p is an existing regular file.
func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

// posterURLs decides how a video tile is thumbnailed. A cached poster yields
// (thumbURL, ""); otherwise ("", captureSrc), where captureSrc is the same-origin,
// Range-served blob URL the client loads into a hidden <video> to grab a frame.
// Private routes through the per-owner cache and the decrypt-serving blob URL.
func (d *Dashboard) posterURLs(pubkey, sha string, private bool) (thumbURL, captureSrc string) {
	if private {
		if fileExists(d.privateThumbPath(pubkey, sha)) {
			return "/thumb?sha=" + sha + "&p=1", ""
		}
		return "", "/app/private-blob?sha=" + sha
	}
	if fileExists(d.thumbPath(sha)) {
		return "/thumb?sha=" + sha, ""
	}
	return "", "/blob?sha=" + sha
}

// ownsPrivate reports whether sha is in the session's private list.
func (d *Dashboard) ownsPrivate(ctx context.Context, sess *session.Session, sha string) bool {
	_, priv, _ := d.cachedView(ctx, sess)
	for _, e := range priv.Entries {
		if strings.EqualFold(e.SHA256, sha) {
			return true
		}
	}
	return false
}

// canPoster reports whether the session may cache a poster for sha: it must be a
// video the requester can actually see (public library, or their private list),
// so a member can't seed cache entries for arbitrary hashes or overwrite a
// non-video's thumbnail slot.
func (d *Dashboard) canPoster(ctx context.Context, sess *session.Session, sha string, private bool) bool {
	folderList, priv, lib := d.cachedView(ctx, sess)
	if private {
		for _, e := range priv.Entries {
			if strings.EqualFold(e.SHA256, sha) {
				k, _ := kindAndExt(e.Type, e.Name)
				return k == "video"
			}
		}
		return false
	}
	typeBySha := d.typeMap(ctx, sess)
	nameBySha := d.nameMap(ctx, sess, folderList)
	for _, it := range lib.Items {
		if strings.EqualFold(it.SHA256, sha) {
			k, _ := kindAndExt(effType(it.Type, typeBySha[sha]), nameBySha[sha])
			return k == "video"
		}
	}
	return false
}

// ThumbPut caches a client-captured video poster (see the block comment above).
// First capture wins; the poster is validated, normalized, and never leaves the
// daemon's disk.
func (d *Dashboard) ThumbPut(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	sha := strings.ToLower(r.URL.Query().Get("sha"))
	if !isSHA256(sha) {
		http.Error(w, "bad sha", http.StatusBadRequest)
		return
	}
	private := r.URL.Query().Get("p") == "1"
	if !d.canPoster(r.Context(), sess, sha, private) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	// Posters are client-captured, not server-generated, so a shared-by-hash cache slot
	// would let one member overwrite another's poster for a public video they both hold.
	// Cache every poster per-owner (public and private alike), so it can't be poisoned
	// cross-member; the read path checks the caller's own poster.
	cp := d.privateThumbPath(sess.Pubkey, sha)
	if fileExists(cp) {
		w.WriteHeader(http.StatusNoContent) // already captured; first one wins
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxPosterBytes+1))
	if err != nil || len(body) > maxPosterBytes {
		http.Error(w, "poster too large", http.StatusRequestEntityTooLarge)
		return
	}
	img, err := decodeImageCapped(body)
	if err != nil {
		http.Error(w, "not an image", http.StatusUnsupportedMediaType)
		return
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, resizeToFit(img, thumbMax), &jpeg.Options{Quality: 82}); err != nil {
		http.Error(w, "encode failed", http.StatusInternalServerError)
		return
	}
	if err := os.MkdirAll(filepath.Dir(cp), 0o700); err == nil {
		_ = os.WriteFile(cp, buf.Bytes(), 0o600)
	}
	w.WriteHeader(http.StatusNoContent)
}

// servedFromCache serves an already-generated image from path, its Content-Type
// deduced from name's extension, and reports whether the file existed.
func servedFromCache(w http.ResponseWriter, r *http.Request, path, name string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	http.ServeContent(w, r, name, time.Time{}, f)
	return true
}

// cacheAndServe writes b to path (best-effort, a failed write just means the
// next request regenerates) and serves it.
func cacheAndServe(w http.ResponseWriter, r *http.Request, path, name string, b []byte) {
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, b, 0o600)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(b))
}

// resizeToFit scales an image down to fit within max on its longest edge,
// high-quality (Catmull-Rom). Images already small are returned unchanged.
func resizeToFit(src image.Image, max int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= max && h <= max {
		return src
	}
	nw, nh := max, h*max/w
	if h > w {
		nw, nh = w*max/h, max
	}
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	return dst
}
