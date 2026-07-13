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

// publishPublicMeta writes (or replaces) a file's kind:30065 public reference
// event (docs/private-files.md) — the addressable, plaintext-tagged carrier of a
// public file's name and NIP-94 metadata. `d = x = sha`, so a rename or a
// placement change replaces in place. No-op error when there's no signer.
func (d *Dashboard) publishPublicMeta(ctx context.Context, sess *session.Session, m privatelist.FileMeta) error {
	if sess.Signer == nil {
		return fmt.Errorf("no signer")
	}
	return d.publish(ctx, sess, nostr.Event{
		Kind: privatelist.PublicFileKind,
		Tags: privatelist.PublicFileTags(m),
	})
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
