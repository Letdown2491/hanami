package dashboard

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
)

// uploadResizeQuality is the JPEG quality used when re-encoding a downscaled
// upload — a good full-image setting (thumbnails use 82, wallpaper 88).
const uploadResizeQuality = 85

// resizeForUpload downscales an uploaded JPEG or PNG whose longest edge exceeds
// max, re-encoding it so the stored blob is the smaller image (JPEG at
// uploadResizeQuality; PNG stays PNG to keep alpha). It returns the new bytes
// and true only when it actually shrank the file; otherwise it returns the
// original bytes and false — for max<=0, a non-image, a format we can't re-encode
// pure-Go (animated GIF, WebP, …), an image already within max, a decode/encode
// error, or a result that didn't come out smaller. Called before the
// public/private split in Upload, so private files are resized in plaintext and
// then encrypted; decoders are registered in thumb.go (same package).
func resizeForUpload(body []byte, max int) ([]byte, bool) {
	if max <= 0 {
		return body, false
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil || (format != "jpeg" && format != "png") {
		return body, false // not an image, or a format we can't re-encode pure-Go
	}
	if cfg.Width <= max && cfg.Height <= max {
		return body, false // already within the cap
	}
	// decodeImageCapped enforces the same 40 MP ceiling the thumbnail path uses, so
	// a decompression-bomb (tiny file declaring huge dimensions, always over the
	// resize cap) can't force a multi-GB RGBA allocation. Over the ceiling → error
	// → the original is stored untouched rather than OOM-ing the daemon.
	img, err := decodeImageCapped(body)
	if err != nil {
		return body, false
	}
	var buf bytes.Buffer
	if format == "png" {
		err = png.Encode(&buf, resizeToFit(img, max))
	} else {
		err = jpeg.Encode(&buf, resizeToFit(img, max), &jpeg.Options{Quality: uploadResizeQuality})
	}
	if err != nil || buf.Len() == 0 || buf.Len() >= len(body) {
		return body, false // encode failed or didn't actually save space
	}
	return buf.Bytes(), true
}
