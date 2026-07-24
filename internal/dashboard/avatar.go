package dashboard

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"hanami/internal/netguard"
)

const avatarMax = 96 // longest edge, px, displayed ~28px, 2× for hi-dpi

func (d *Dashboard) avatarPath(pk, ver string) string {
	return filepath.Join(d.cfg.DataDir, "avatars", pk+"-"+ver+".png")
}

// Avatar serves the signed-in user's profile picture. The picture URL comes from
// their kind:0 metadata; the image itself is fetched here and proxied + cached
// on disk, so the browser never contacts the remote avatar host, the same
// privacy rule as blob thumbnails (no IP/referrer leak). When there's no picture
// or it can't be fetched/decoded, a deterministic identicon is served instead,
// so the header chip always renders something.
func (d *Dashboard) Avatar(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSession(w, r)
	if !ok {
		return
	}
	// ?pk=<hex> serves a share recipient's avatar (for the Shared links page).
	// Gated to pubkeys that are actually a recipient of one of the caller's
	// shares, so hanami never becomes an open avatar proxy for arbitrary keys.
	target, pic, resolved := sess.Pubkey, d.profileFor(sess).Picture, d.profileResolved(sess.Pubkey)
	if pk := r.URL.Query().Get("pk"); pk != "" && pk != sess.Pubkey {
		if !d.isShareRecipient(sess.Pubkey, pk) {
			d.serveIdenticon(w, pk, identiconCacheStable)
			return
		}
		target, pic, resolved = pk, d.profileForPubkey(pk).Picture, d.profileResolved(pk)
	}
	if !isHTTPURL(pic) {
		// While a profile is still resolving, the identicon is a placeholder: serve
		// it with no-store so the browser re-requests once the real picture lands,
		// instead of pinning the placeholder for an hour.
		cache := identiconCacheStable
		if !resolved {
			cache = "no-store"
		}
		d.serveIdenticon(w, target, cache)
		return
	}
	cp := d.avatarPath(target, shortHash(pic))
	w.Header().Set("cache-control", "private, max-age=86400")

	if servedFromCache(w, r, cp, "avatar.png") {
		return
	}
	// Bound concurrent decodes (see Thumb): fetchImage decodes a remote image (up to
	// ~160 MB at the 40 MP cap) after an 8 MiB download cap. Gate it on the read-fetch
	// limiter (separate from uploads), so a slow remote avatar fetch can't starve browser
	// uploads. The output PNG is small, so holding the slot through cache-write + serve is
	// cheap.
	if !d.readFetch.acquire(r.Context()) {
		return
	}
	defer d.readFetch.release()
	img, err := fetchImage(r.Context(), pic)
	if err != nil {
		d.serveIdenticon(w, target, identiconCacheRetry)
		return
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, resizeToFit(img, avatarMax)); err != nil {
		d.serveIdenticon(w, target, identiconCacheRetry)
		return
	}
	cacheAndServe(w, r, cp, "avatar.png", buf.Bytes())
}

// avatarClient fetches remote avatars behind the shared SSRF guard (validates
// the post-DNS IP at dial time, re-checked on each redirect hop). The picture
// URL comes from the user's own kind:0, but the daemon must never be steerable
// into probing internal services or reading cloud metadata.
var avatarClient = netguard.NewClient(12 * time.Second)

// fetchImage GETs and decodes a remote image with a timeout and a size cap,
// through the SSRF-guarded client above.
func fetchImage(ctx context.Context, url string) (image.Image, error) {
	rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := avatarClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 8<<20)) // 8 MiB cap
	if err != nil {
		return nil, err
	}
	return decodeImageCapped(data) // header-checked to avoid a decompression bomb
}

const (
	identiconCacheStable = "private, max-age=3600" // stable identity, no picture set
	identiconCacheRetry  = "private, max-age=300"  // a picture exists but the fetch failed; retry soon
)

func (d *Dashboard) serveIdenticon(w http.ResponseWriter, pk, cache string) {
	w.Header().Set("content-type", "image/svg+xml")
	w.Header().Set("cache-control", cache)
	_, _ = io.WriteString(w, identiconSVG(pk))
}

func (d *Dashboard) profileResolved(pk string) bool {
	d.profileMu.Lock()
	defer d.profileMu.Unlock()
	return d.profiles[pk].ok
}

// identiconSVG renders a deterministic 5×5 mirrored blockie from the pubkey,
// stable per identity, no external data, themable hue.
func identiconSVG(pk string) string {
	sum := sha256.Sum256([]byte(pk))
	hue := int(sum[0]) * 360 / 256
	fg := fmt.Sprintf("hsl(%d,52%%,58%%)", hue)
	bg := fmt.Sprintf("hsl(%d,26%%,26%%)", hue)
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 5 5" width="64" height="64" shape-rendering="crispEdges">`)
	fmt.Fprintf(&b, `<rect width="5" height="5" fill="%s"/>`, bg)
	for y := 0; y < 5; y++ {
		for x := 0; x < 3; x++ {
			if sum[1+y*3+x]&1 == 0 {
				continue
			}
			fmt.Fprintf(&b, `<rect x="%d" y="%d" width="1" height="1" fill="%s"/>`, x, y, fg)
			if x < 2 { // mirror the two inner columns onto the right half
				fmt.Fprintf(&b, `<rect x="%d" y="%d" width="1" height="1" fill="%s"/>`, 4-x, y, fg)
			}
		}
	}
	b.WriteString(`</svg>`)
	return b.String()
}

func isHTTPURL(s string) bool {
	return strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:6])
}
