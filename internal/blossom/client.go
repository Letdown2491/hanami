package blossom

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"hanami/internal/netguard"
	"hanami/internal/signer"
)

// Timeouts so a slow or unresponsive server/relay can't hang a render or upload.
// The TS daemon used AbortSignal.timeout for the same reason.
const (
	listTimeout   = 12 * time.Second
	uploadTimeout = 120 * time.Second
	deleteTimeout = 30 * time.Second
	fetchTimeout  = 60 * time.Second

	// maxBlobFetch bounds an in-memory blob read, so a malicious/compromised
	// server can't return a multi-GB body and OOM the daemon.
	maxBlobFetch = 512 << 20 // 512 MiB
	// maxListBody bounds a single /list page response.
	maxListBody = 32 << 20 // 32 MiB

	// maxListPages bounds pagination so a server that ignores the cursor, or a
	// pathological one, can't loop forever. Far past any real library.
	maxListPages = 1000
	// maxListTotal caps total accumulated descriptors so a compromised/hostile
	// server can't drive memory unbounded across many unique-sha pages. Generous
	// (far beyond any real library) but finite.
	maxListTotal = 500_000
)

// errListAuthRequired marks a /list page that returned 401/403, so ListServer can sign a
// BUD-11 token and retry (auth-on-401) instead of failing. It is never surfaced past
// ListServer, which either retries successfully or returns the underlying error.
var errListAuthRequired = errors.New("list requires authorization")

// listAuthNeeded remembers which servers demanded authorization for /list, so later calls
// send the (cached) token upfront instead of paying a wasted unauthed round-trip on every
// refresh. Deliberately never unlearned: worst case a server that stops requiring auth
// keeps receiving a valid token, which is harmless. Process-lifetime, tiny (one bool per
// distinct server base URL).
var (
	listAuthNeededMu sync.Mutex
	listAuthNeeded   = map[string]bool{}
)

func rememberListAuth(base string) {
	listAuthNeededMu.Lock()
	listAuthNeeded[base] = true
	listAuthNeededMu.Unlock()
}

func listAuthRemembered(base string) bool {
	listAuthNeededMu.Lock()
	defer listAuthNeededMu.Unlock()
	return listAuthNeeded[base]
}

// guardedClient routes every outbound call to a user-supplied server URL through
// the shared SSRF guard: it blocks link-local/cloud-metadata (the high-value
// pivot) and re-validates on each redirect hop, while still allowing loopback and
// LAN/Tailscale addresses (self-hosted Blossom servers are legitimate). Per-
// request deadlines come from the caller's context. Defaults to the relaxed
// self-hosted policy; SetServerPolicy tightens it for a public instance.
var guardedClient = netguard.NewServerClient(0, true)

// SetServerPolicy selects the outbound-server SSRF policy. Call once at startup
// after config load, before serving: with allowPrivate false, loopback/LAN/CGNAT
// server URLs are rejected (public multi-tenant hardening). Not safe to call
// concurrently with in-flight requests, which is why it runs at boot only.
func SetServerPolicy(allowPrivate bool) {
	guardedClient = netguard.NewServerClient(0, allowPrivate)
}

// peerClient reaches CONFIGURED federation peers. A peer URL is operator-supplied
// trusted config (config.toml or the owner-only Peers pane), NOT a member-supplied
// server URL, so it is exempt from the anti-SSRF policy: this is what lets a
// hardened public instance (restrict_servers_to_public) back up to a peer on a
// private/ULA address — e.g. a FIPS `<npub>.fips` host (fd00::/8). Stays relaxed
// regardless of SetServerPolicy.
var peerClient = netguard.NewServerClient(0, true)

// PeerClient is the always-relaxed client for reaching a configured peer. Pass it
// to ListServer/HasBlob/Upload on the peer-replication path.
func PeerClient() *http.Client { return peerClient }

// pickClient returns a caller-supplied client, else the SSRF-guarded default.
func pickClient(client []*http.Client) *http.Client {
	if len(client) > 0 && client[0] != nil {
		return client[0]
	}
	return guardedClient
}

// BlobDescriptor is a blob's metadata as returned by /list and /upload.
type BlobDescriptor struct {
	SHA256   string `json:"sha256"`
	URL      string `json:"url,omitempty"`
	Size     int64  `json:"size,omitempty"`
	Type     string `json:"type,omitempty"`
	Uploaded int64  `json:"uploaded,omitempty"`
}

// LocalStore is the subset of the built-in blob store the client uses for its
// in-process fast-path. blobstore.Store satisfies it; declaring it here keeps
// the client free of a hard dependency on the server's storage package.
type LocalStore interface {
	Has(sha256 string) bool
	LoadBlob(ctx context.Context, sha256, ext string) (io.ReadSeeker, error)
}

func trimBase(server string) string { return strings.TrimRight(server, "/") }

// SHA256Hex is the content address of some bytes.
func SHA256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func reason(res *http.Response) string {
	if r := res.Header.Get("x-reason"); r != "" {
		return r
	}
	b, _ := io.ReadAll(io.LimitReader(res.Body, 140))
	return string(b)
}

// ListServer enumerates a pubkey's blobs on a server (BUD-12 /list), following
// cursor pagination (?cursor=<sha of the last blob>) so a server that caps a page
// (e.g. nostr.build at 100) is fully enumerated instead of silently truncated. A
// signed token is sent when a signer is available (many servers reject anonymous
// /list); it's signed ONCE and reused across pages, so a bunker isn't asked to
// sign per page. The loop is robust to servers that don't paginate (they return
// one array; the repeat page is all-duplicates and stops it) and to servers that
// ignore the cursor (a page with nothing new stops it), so the returned count is
// itself the signal of whether a server actually supports cursor pagination.
//
// NOTE: BUD-12 marks /list "optional and unrecommended"; HasBlob (HEAD) is the
// reliable placement primitive, and the authoritative set of a user's blobs is
// their own nostr events, not any server's /list. This stays as a best-effort
// accelerator.
func ListServer(ctx context.Context, server, pubkey string, s signer.Signer, client ...*http.Client) ([]BlobDescriptor, error) {
	base := trimBase(server)
	// Try unauthed first: most Blossom servers serve /list publicly, so the common case
	// makes NO signer call. Only if a server actually demands authorization (401/403) do we
	// sign a BUD-11 token, once, below. Signing on demand instead of upfront is what stops a
	// burst of durability /list calls from hammering the NIP-07 browser bridge (or prompting
	// a NIP-55 signer on mobile) for servers that never needed a token. A server that 401'd
	// once is REMEMBERED (listAuthNeeded), so later calls send the (cached) token upfront
	// instead of paying a guaranteed-wasted unauthed round-trip on every refresh.
	authHeader := ""
	triedAuth := false
	if s != nil && listAuthRemembered(base) {
		actx, cancel := context.WithTimeout(ctx, listTimeout)
		auth, aerr := ListAuthHeader(actx, s, base) // cached per (signer, server); re-signs only near expiry
		cancel()
		if aerr != nil {
			return nil, aerr
		}
		authHeader, triedAuth = auth, true
	}

	var all []BlobDescriptor
	seen := map[string]bool{}
	cursor := ""
	for page := 0; page < maxListPages; page++ {
		batch, err := listPage(ctx, base, pubkey, cursor, authHeader, client...)
		if err != nil {
			// The server requires authorization to list: sign a token ONCE (cached per
			// signer+server) and retry the first page authed.
			if page == 0 && !triedAuth && s != nil && errors.Is(err, errListAuthRequired) {
				triedAuth = true
				rememberListAuth(base) // send the token upfront next time
				actx, cancel := context.WithTimeout(ctx, listTimeout)
				auth, aerr := ListAuthHeader(actx, s, base)
				cancel()
				if aerr != nil {
					// Surfaced as the signer error (not the server's 401): the actionable
					// problem is that we couldn't sign the token. NOTE: the GET auth-on-401
					// path (FetchBlob) deliberately differs, returning the original HTTP
					// error there, because for a fetch the server's answer is the story.
					return nil, aerr
				}
				authHeader = auth
				page-- // redo page 0, now with the token
				continue
			}
			if page == 0 {
				return nil, err // the first page failing is a real error
			}
			break // a later page failing: return what we have, not nothing
		}
		if len(batch) == 0 {
			break // no more results
		}
		progressed := false
		for _, b := range batch {
			sha := strings.ToLower(b.SHA256)
			if sha == "" || seen[sha] {
				continue
			}
			seen[sha] = true
			all = append(all, b)
			progressed = true
		}
		// A page with nothing new means the server repeated an earlier page or
		// ignored the cursor, so there's no way to page further.
		if !progressed || len(all) >= maxListTotal {
			break
		}
		cursor = strings.ToLower(batch[len(batch)-1].SHA256)
	}
	return all, nil
}

// listPage fetches one /list page (cursor "" = the first page, sent with no query
// so a server's default response is unchanged), authorised by a header pre-signed
// once by ListServer and reused across pages. Deliberately sends NO limit: some
// servers return FEWER results when a limit is present than for the bare /list,
// so the cursor alone drives pagination.
func listPage(ctx context.Context, base, pubkey, cursor, authHeader string, client ...*http.Client) ([]BlobDescriptor, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	target := base + "/list/" + pubkey
	if cursor != "" {
		target += "?cursor=" + url.QueryEscape(cursor)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("accept", "application/json")
	if authHeader != "" {
		req.Header.Set("authorization", authHeader)
	}
	res, err := pickClient(client).Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		// Distinguishable so ListServer can sign a BUD-11 token and retry (auth-on-401),
		// rather than treating a server that just wants authorization as a hard failure.
		return nil, fmt.Errorf("%w: HTTP %d · %s", errListAuthRequired, res.StatusCode, reason(res))
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d · %s", res.StatusCode, reason(res))
	}
	var blobs []BlobDescriptor
	if err := json.NewDecoder(io.LimitReader(res.Body, maxListBody)).Decode(&blobs); err != nil {
		return nil, fmt.Errorf("unexpected /list response: %w", err)
	}
	return blobs, nil
}

// HasBlob checks whether a server currently holds a blob via HEAD /<sha256>
// (BUD-01), the mandatory, universal presence check. Unlike /list (BUD-12
// marks it optional and "unrecommended", so many servers omit it), every
// conformant server answers HEAD, making this the reliable basis for durability
// verification. It also returns the advertised Sunset time (BUD-01), zero if
// none, so a scrub can repair before a blob is scheduled to expire.
//
// The three outcomes are distinct on purpose: (present, _, nil) it's there;
// (false, _, nil) the server answered and does NOT have it (a real gap); and
// (false, _, err) the server was unreachable (unknown, do not treat as a gap).
func HasBlob(ctx context.Context, server, sha256 string, client ...*http.Client) (present bool, sunset time.Time, err error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, trimBase(server)+"/"+sha256, nil)
	if err != nil {
		return false, time.Time{}, err
	}
	res, err := pickClient(client).Do(req)
	if err != nil {
		return false, time.Time{}, err
	}
	defer res.Body.Close()
	if s := res.Header.Get("sunset"); s != "" {
		if t, e := http.ParseTime(s); e == nil {
			sunset = t
		}
	}
	switch res.StatusCode {
	case http.StatusOK, http.StatusPartialContent, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true, sunset, nil
	case http.StatusNotFound, http.StatusGone:
		return false, sunset, nil
	default:
		return false, sunset, fmt.Errorf("HEAD %s → HTTP %d", sha256, res.StatusCode)
	}
}

// blobStored reports whether an upload or mirror response means the server holds
// the blob: 201 when it was newly stored, 200 when it already had it (BUD-02/04).
// Servers that predate that distinction, hanami's own included, answer 200 to both.
func blobStored(status int) bool {
	return status == http.StatusOK || status == http.StatusCreated
}

// uploadRejected does a BUD-06 HEAD /upload requirements check before sending
// the body: it lets a server decline a blob it would reject (too large, wrong
// media type) without wasting the transfer, which is the common case when
// replicating an encrypted octet-stream to a media-only CDN (415) or an oversized
// blob (413). It's advisory: only a definitive content rejection (413/415) blocks
// the upload; an unimplemented endpoint, an auth/other status, or any transport
// error falls through to the authoritative PUT. Returns a reason when it blocks.
func uploadRejected(ctx context.Context, base, sha string, size int, contentType string, s signer.Signer, client ...*http.Client) (string, bool) {
	hctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(hctx, http.MethodHead, base+"/upload", nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("x-sha-256", sha)
	req.Header.Set("x-content-length", strconv.Itoa(size))
	if contentType != "" {
		req.Header.Set("x-content-type", contentType)
	}
	// A best-effort upload token: servers that gate the check on auth get one, but
	// its absence never turns into a false rejection (only 413/415 block).
	if auth, err := AuthHeader(hctx, s, "upload", base, sha); err == nil {
		req.Header.Set("authorization", auth)
	}
	res, err := pickClient(client).Do(req)
	if err != nil {
		return "", false // unreachable/timeout: let the PUT decide
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType:
		return reason(res), true
	default:
		return "", false
	}
}

// Upload PUTs bytes to a server with a BUD-11 upload token (BUD-02). Ports
// upload.ts. Returns the server's descriptor.
func Upload(ctx context.Context, server string, body []byte, contentType string, s signer.Signer, client ...*http.Client) (BlobDescriptor, error) {
	ctx, cancel := context.WithTimeout(ctx, uploadTimeout)
	defer cancel()
	base := trimBase(server)
	sha := SHA256Hex(body)
	ct := contentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	if why, rejected := uploadRejected(ctx, base, sha, len(body), ct, s, client...); rejected {
		return BlobDescriptor{}, fmt.Errorf("server won't accept this blob: %s", why)
	}
	auth, err := AuthHeader(ctx, s, "upload", base, sha)
	if err != nil {
		return BlobDescriptor{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, base+"/upload", bytes.NewReader(body))
	if err != nil {
		return BlobDescriptor{}, err
	}
	req.Header.Set("authorization", auth)
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	req.Header.Set("content-type", contentType)
	req.Header.Set("x-sha-256", sha) // lets the server refuse before reading the body
	res, err := pickClient(client).Do(req)
	if err != nil {
		return BlobDescriptor{}, err
	}
	defer res.Body.Close()
	if !blobStored(res.StatusCode) {
		return BlobDescriptor{}, fmt.Errorf("HTTP %d · %s", res.StatusCode, reason(res))
	}
	var d BlobDescriptor
	if err := json.NewDecoder(res.Body).Decode(&d); err != nil || d.SHA256 == "" {
		// Fall back to the address we uploaded even if the descriptor is sparse.
		d = BlobDescriptor{SHA256: sha, URL: base + "/" + sha}
	}
	return d, nil
}

// UploadStream is Upload for a blob whose bytes are streamed from r and whose
// sha256 is already known (the caller spooled the ciphertext to the local store
// and re-reads it). size is the exact byte length, sent as Content-Length. The
// blob is never buffered in memory here, so a large file uploads with bounded
// memory. Same auth, pre-check, and descriptor handling as Upload.
func UploadStream(ctx context.Context, server string, r io.Reader, sha string, size int64, contentType string, s signer.Signer, client ...*http.Client) (BlobDescriptor, error) {
	ctx, cancel := context.WithTimeout(ctx, uploadTimeout)
	defer cancel()
	base := trimBase(server)
	ct := contentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	if why, rejected := uploadRejected(ctx, base, sha, int(size), ct, s, client...); rejected {
		return BlobDescriptor{}, fmt.Errorf("server won't accept this blob: %s", why)
	}
	auth, err := AuthHeader(ctx, s, "upload", base, sha)
	if err != nil {
		return BlobDescriptor{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, base+"/upload", r)
	if err != nil {
		return BlobDescriptor{}, err
	}
	req.ContentLength = size
	req.Header.Set("authorization", auth)
	req.Header.Set("content-type", ct)
	req.Header.Set("x-sha-256", sha)
	res, err := pickClient(client).Do(req)
	if err != nil {
		return BlobDescriptor{}, err
	}
	defer res.Body.Close()
	if !blobStored(res.StatusCode) {
		return BlobDescriptor{}, fmt.Errorf("HTTP %d · %s", res.StatusCode, reason(res))
	}
	var d BlobDescriptor
	if err := json.NewDecoder(res.Body).Decode(&d); err != nil || d.SHA256 == "" {
		d = BlobDescriptor{SHA256: sha, URL: base + "/" + sha}
	}
	return d, nil
}

// MirrorFetch fetches an inbound-mirror source URL through the SSRF-guarded
// client and returns the bytes plus the source's Content-Type. netguard always
// denies cloud-metadata/multicast/unspecified addresses and denies LAN/loopback
// too under the strict policy (restrict_servers_to_public), so a member can't
// point /mirror at the host's internal network. The read is bounded by maxBytes
// (0 → the process-wide fetch ceiling) so a hostile source can't stream forever.
func MirrorFetch(ctx context.Context, rawURL string, maxBytes int64) ([]byte, string, error) {
	if maxBytes <= 0 || maxBytes > maxBlobFetch {
		maxBytes = maxBlobFetch
	}
	fctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(fctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	res, err := guardedClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("source returned HTTP %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(b)) > maxBytes {
		return nil, "", fmt.Errorf("source blob exceeds the %d-byte cap", maxBytes)
	}
	return b, res.Header.Get("Content-Type"), nil
}

// Mirror tells a target server to pull a blob it doesn't have from sourceURL
// (BUD-04 PUT /mirror), authorized by an upload-scoped BUD-11 token carrying the
// blob's hash. The blob's bytes never pass through hanami, the server fetches
// them directly, so this is a cheap way to replicate across servers.
func Mirror(ctx context.Context, target, sourceURL, sha256 string, s signer.Signer) error {
	ctx, cancel := context.WithTimeout(ctx, uploadTimeout)
	defer cancel()
	base := trimBase(target)
	auth, err := AuthHeader(ctx, s, "upload", base, sha256)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]string{"url": sourceURL})
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, base+"/mirror", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("authorization", auth)
	req.Header.Set("content-type", "application/json")
	res, err := guardedClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if !blobStored(res.StatusCode) {
		return fmt.Errorf("HTTP %d · %s", res.StatusCode, reason(res))
	}
	return nil
}

// Delete removes a blob from a server (BUD-12). A 404 is treated as success so a
// partial delete can be retried. Ports delete.ts.
func Delete(ctx context.Context, server, sha256 string, s signer.Signer) error {
	ctx, cancel := context.WithTimeout(ctx, deleteTimeout)
	defer cancel()
	base := trimBase(server)
	auth, err := AuthHeader(ctx, s, "delete", base, sha256)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, base+"/"+sha256, nil)
	if err != nil {
		return err
	}
	req.Header.Set("authorization", auth)
	res, err := guardedClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusOK || res.StatusCode == http.StatusNotFound {
		return nil
	}
	return fmt.Errorf("HTTP %d · %s", res.StatusCode, reason(res))
}

// OpenBlob returns a seekable reader for a blob the local store holds, so a
// handler can stream it (http.ServeContent, with Range) instead of buffering the
// whole thing in memory. ok is false when the content isn't local; the caller then
// falls back to FetchBlob, which heals it from a server (a remote body isn't
// seekable and must be buffered to verify its hash anyway, so only the local path
// can stream). The returned reader is an *os.File; close it via an io.Closer
// assertion when done.
func OpenBlob(ctx context.Context, local LocalStore, sha256 string) (rs io.ReadSeeker, ok bool, err error) {
	if local == nil || !local.Has(sha256) {
		return nil, false, nil
	}
	r, err := local.LoadBlob(ctx, sha256, "")
	if err != nil {
		return nil, false, err
	}
	return r, true, nil
}

// FetchBlob returns a blob's bytes, preferring the in-process local store when
// it holds the content, and otherwise healing across the given servers by hash
// (Blossom is content-addressed, so the same sha can come from any server that
// has it). local may be nil. Generalizes the healing loop in privateBlob.ts.
// FetchBlob returns a blob's bytes, local store first, then each server in turn.
// An optional signer lets it retry a read that a server gates behind BUD-11 auth
// (a 401/403 GET is re-issued once with a `get` token); public reads never need
// it, so the signer is optional and its absence just means no retry.
func FetchBlob(ctx context.Context, local LocalStore, servers []string, sha256 string, signers ...signer.Signer) ([]byte, error) {
	var s signer.Signer
	if len(signers) > 0 {
		s = signers[0]
	}
	if local != nil && local.Has(sha256) {
		r, err := local.LoadBlob(ctx, sha256, "")
		if err == nil {
			if b, err := io.ReadAll(r); err == nil {
				if c, ok := r.(io.Closer); ok {
					c.Close()
				}
				return b, nil
			}
		}
	}
	var lastErr error
	fetchOne := func(base string) ([]byte, error) {
		attempt := func(auth string) ([]byte, int, error) {
			rctx, cancel := context.WithTimeout(ctx, fetchTimeout)
			defer cancel()
			req, err := http.NewRequestWithContext(rctx, http.MethodGet, base+"/"+sha256, nil)
			if err != nil {
				return nil, 0, err
			}
			if auth != "" {
				req.Header.Set("authorization", auth)
			}
			res, err := guardedClient.Do(req)
			if err != nil {
				return nil, 0, err
			}
			defer res.Body.Close()
			if res.StatusCode != http.StatusOK {
				return nil, res.StatusCode, fmt.Errorf("%s → HTTP %d", base, res.StatusCode)
			}
			b, err := io.ReadAll(io.LimitReader(res.Body, maxBlobFetch+1))
			if err != nil {
				return nil, res.StatusCode, err
			}
			return b, res.StatusCode, nil
		}
		b, status, err := attempt("")
		// A server that gates reads answers 401/403; retry once with a BUD-11 get
		// token if we can sign one. Public servers never hit this path.
		if s != nil && (status == http.StatusUnauthorized || status == http.StatusForbidden) {
			if auth, aerr := AuthHeader(ctx, s, "get", base, sha256); aerr == nil {
				b, _, err = attempt(auth)
			}
		}
		if err != nil {
			return nil, err
		}
		if len(b) > maxBlobFetch {
			return nil, fmt.Errorf("%s → blob exceeds %d-byte cap", base, maxBlobFetch)
		}
		// Content integrity: a remote server must return bytes matching the
		// requested hash. Without this, a malicious/compromised server can poison
		// a blob that then gets cached, re-stored, or served under a hash it
		// doesn't match. Reject mismatches (the local store is already trusted).
		if SHA256Hex(b) != sha256 {
			return nil, fmt.Errorf("%s → content hash mismatch", base)
		}
		return b, nil
	}
	for _, server := range servers {
		b, err := fetchOne(trimBase(server))
		if err != nil {
			lastErr = err
			continue
		}
		return b, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("blob %s not found on any of %d server(s)", sha256, len(servers))
	}
	return nil, lastErr
}
