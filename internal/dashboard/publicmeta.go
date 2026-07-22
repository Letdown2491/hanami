package dashboard

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"strconv"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/privatelist"
	"hanami/internal/session"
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

// deletePublicMeta publishes a NIP-09 deletion for a file's kind:30065 event. A
// no-op on relays when none exists, so it is always safe to call alongside a
// blob delete.
func (d *Dashboard) deletePublicMeta(ctx context.Context, sess *session.Session, sha string) error {
	if sess.Signer == nil {
		return nil
	}
	addr := fmt.Sprintf("%d:%s:%s", privatelist.PublicFileKind, sess.Pubkey, sha)
	return d.publish(ctx, sess, nostr.Event{Kind: 5, Tags: nostr.Tags{
		nostr.Tag{"a", addr},
		nostr.Tag{"k", strconv.Itoa(privatelist.PublicFileKind)},
	}})
}
