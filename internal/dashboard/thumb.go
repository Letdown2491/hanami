package dashboard

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif" // register decoders
	"image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // register webp decoder

	"hanami/internal/blossom"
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

// ClearThumbCache deletes the on-disk thumbnail cache (regenerated on demand).
func (d *Dashboard) ClearThumbCache(w http.ResponseWriter, r *http.Request) {
	// The thumbnail cache is shared instance state: owner-only.
	if sess := d.sessions.ForRequest(r); sess == nil || !d.cfg.IsOwner(sess.Pubkey) {
		http.Redirect(w, r, "/settings?p=storage", http.StatusSeeOther)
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

	cp := d.thumbPath(sha)
	if servedFromCache(w, r, cp, sha+".jpg") {
		return
	}
	data, err := blossom.FetchBlob(r.Context(), d.store, sess.Servers, sha)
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
	if err := jpeg.Encode(&buf, resizeToFit(src, thumbMax), &jpeg.Options{Quality: 82}); err != nil {
		http.Error(w, "encode failed", http.StatusInternalServerError)
		return
	}
	cacheAndServe(w, r, cp, sha+".jpg", buf.Bytes())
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
