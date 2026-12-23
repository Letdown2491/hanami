package blossom

import (
	"encoding/base64"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/nbd-wtf/go-nostr"
)

// BUD-11 requires Base64url without padding, while much of the ecosystem sends
// standard base64. Both must parse, at every padding length.
func TestParseAuthAcceptsBothBase64Forms(t *testing.T) {
	sk := nostr.GeneratePrivateKey()
	for _, content := range []string{"???>>>", "???>>>a", "???>>>ab"} {
		ev := nostr.Event{
			Kind: blossomAuthKind, CreatedAt: nostr.Now(), Content: content,
			Tags: nostr.Tags{{"t", "upload"}, {"expiration", strconv.FormatInt(int64(nostr.Now())+60, 10)}},
		}
		if err := ev.Sign(sk); err != nil {
			t.Fatal(err)
		}
		j, err := json.Marshal(&ev)
		if err != nil {
			t.Fatal(err)
		}
		std := "Nostr " + base64.StdEncoding.EncodeToString(j)
		for name, enc := range map[string]*base64.Encoding{
			"standard": base64.StdEncoding, "standard unpadded": base64.RawStdEncoding,
			"url-safe": base64.RawURLEncoding, "url-safe padded": base64.URLEncoding,
		} {
			hdr := "Nostr " + enc.EncodeToString(j)
			got, err := ParseAuth(hdr)
			if err != nil || got == nil || got.ID != ev.ID {
				t.Errorf("%s: ev=%v err=%v", name, got, err)
			}
			if s := StandardAuthHeader(hdr); s != std {
				t.Errorf("%s: StandardAuthHeader = %q, want %q", name, s, std)
			}
		}
	}
	for _, h := range []string{"", "Bearer a-b_c", "Nostr @@@not-base64"} {
		if s := StandardAuthHeader(h); s != h {
			t.Errorf("StandardAuthHeader(%q) = %q, want it unchanged", h, s)
		}
	}
}
