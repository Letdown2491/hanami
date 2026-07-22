package dashboard

import (
	"bytes"
	"image"
	"strconv"
)

// imageDim returns the "WxH" pixel dimensions of an image blob, or "" if the
// bytes aren't a decodable image. It reads only the header (DecodeConfig), so it
// is cheap enough to run on every upload. Decoders are registered in thumb.go.
func imageDim(body []byte) string {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return ""
	}
	return strconv.Itoa(cfg.Width) + "x" + strconv.Itoa(cfg.Height)
}
