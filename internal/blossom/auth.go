// Package blossom is hanami's client-side Blossom I/O: talking BUD to remote
// servers (list, upload, delete, fetch) as a generic client, plus a local
// fast-path that reads blobs straight from the built-in store in-process. It is
// the counterpart to the server half (which uses khatru/blossom); this package
// never imports it — the two only meet over the wire, keeping the client
// honestly generic against any Blossom server.
package blossom

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/signer"
)

const blossomAuthKind = 24242

// authContent is the human-readable purpose string BUD-11 requires per verb.
var authContent = map[string]string{
	"get":    "Retrieve blob",
	"upload": "Upload blob",
	"list":   "List blobs",
	"delete": "Delete blob",
	"media":  "Optimize media",
}

// AuthHeader builds an `Authorization: Nostr <base64>` header for a Blossom
// action: a kind-24242 event carrying the verb in a `t` tag, a human-readable
// `content`, a 5-minute NIP-40 `expiration`, and the bare-domain `server` tag
// (BUD-11 requires a lowercase domain, not a full URL). upload/get/delete/mirror
// also carry the blob hash in `x`. Ports src/blossom/auth.ts.
//
// Encoding note: BUD-11's text says the token MUST be Base64url without padding,
// but that is ahead of the reference stack — khatru's server (which hanami runs)
// decodes with StdEncoding, and hzrd149's blossom-client-sdk emits StdEncoding.
// Standard base64 is therefore the universally-accepted form; a Base64url token
// is rejected by khatru-based servers. We deliberately match the deployed
// ecosystem over the spec's letter here.
func AuthHeader(ctx context.Context, s signer.Signer, verb, serverURL, sha256 string) (string, error) {
	u, err := url.Parse(serverURL)
	if err != nil {
		return "", err
	}
	content := authContent[verb]
	if content == "" {
		content = "Blossom " + verb
	}
	now := nostr.Now()
	ev := &nostr.Event{
		Kind:      blossomAuthKind,
		CreatedAt: now,
		Content:   content,
		Tags: nostr.Tags{
			{"t", verb},
			{"expiration", strconv.FormatInt(int64(now)+300, 10)},
			{"server", strings.ToLower(u.Hostname())},
		},
	}
	if sha256 != "" {
		ev.Tags = append(ev.Tags, nostr.Tag{"x", sha256})
	}
	if err := s.SignEvent(ctx, ev); err != nil {
		return "", err
	}
	j, err := json.Marshal(ev)
	if err != nil {
		return "", err
	}
	return "Nostr " + base64.StdEncoding.EncodeToString(j), nil
}
