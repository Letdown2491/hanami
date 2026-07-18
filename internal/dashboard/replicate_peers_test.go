package dashboard

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	khatrublossom "github.com/fiatjaf/khatru/blossom"

	"hanami/internal/blossom"
	"hanami/internal/session"
	"hanami/internal/signer"
)

// replicateToPeer must (1) stream the bytes to the peer itself, never handing it
// a source URL (no /mirror request), and (2) be idempotent: once the peer HEADs
// present, it uploads nothing more.
func TestReplicateToPeerIsolatedAndIdempotent(t *testing.T) {
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	d, store := testDash(t, sessions)
	ctx := context.Background()

	body := []byte("peer replica fixture")
	sha := blossom.SHA256Hex(body)
	owner, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	if err := store.Put(ctx, khatrublossom.BlobDescriptor{
		SHA256: sha, Size: len(body), Type: "text/plain",
		URL: "http://local/" + sha, Uploaded: nostr.Now(),
	}, owner, "", body); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var paths []string
	present := false
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.Path)
		here := present
		mu.Unlock()
		switch {
		case r.Method == http.MethodHead && r.URL.Path == "/upload":
			w.WriteHeader(http.StatusOK) // upload pre-check: not 413/415 → proceed
		case r.Method == http.MethodPut && r.URL.Path == "/upload":
			mu.Lock()
			present = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"sha256": sha, "url": "x/" + sha})
		case r.Method == http.MethodHead: // HEAD /<sha> : HasBlob probe
			if here {
				w.WriteHeader(http.StatusOK)
			} else {
				w.WriteHeader(http.StatusNotFound)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer peer.Close()

	node, _ := signer.NewLocal(nostr.GeneratePrivateKey())

	// First pass: peer is empty → it uploads.
	copied, reachable, err := d.replicateToPeer(ctx, node, peer.URL, sha, "text/plain")
	if err != nil || !copied || !reachable {
		t.Fatalf("first replicate: copied=%v reachable=%v err=%v, want true true nil", copied, reachable, err)
	}
	// Second pass: peer now HEADs present → no upload.
	copied, _, err = d.replicateToPeer(ctx, node, peer.URL, sha, "text/plain")
	if err != nil || copied {
		t.Fatalf("second replicate: copied=%v err=%v, want copied=false nil", copied, err)
	}

	mu.Lock()
	defer mu.Unlock()
	puts := 0
	for _, p := range paths {
		if strings.Contains(p, "/mirror") {
			t.Errorf("peer isolation broken: replication issued a /mirror request (%s)", p)
		}
		if strings.HasPrefix(p, "PUT /upload") {
			puts++
		}
	}
	if puts != 1 {
		t.Errorf("PUT /upload count = %d, want exactly 1 (idempotent)", puts)
	}
}

// The driver gets the peer's existing set in ONE /list call, then pushes only the
// blobs the peer is missing, and records an accurate synced status.
func TestReplicateToPeersOnceListDiff(t *testing.T) {
	ctx := context.Background()
	var mu sync.Mutex
	present := map[string]bool{}
	listCalls, uploads := 0, 0
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/list/"):
			listCalls++
			out := []map[string]any{}
			for sha := range present {
				out = append(out, map[string]any{"sha256": sha, "url": "x/" + sha})
			}
			_ = json.NewEncoder(w).Encode(out)
		case r.Method == http.MethodHead && r.URL.Path == "/upload":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPut && r.URL.Path == "/upload":
			uploads++
			body, _ := io.ReadAll(r.Body)
			sha := blossom.SHA256Hex(body)
			present[sha] = true
			_ = json.NewEncoder(w).Encode(map[string]any{"sha256": sha, "url": "x/" + sha})
		case r.Method == http.MethodHead: // HEAD /<sha>
			if present[strings.TrimPrefix(r.URL.Path, "/")] {
				w.WriteHeader(http.StatusOK)
			} else {
				w.WriteHeader(http.StatusNotFound)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer peer.Close()

	d, node := ownerDashWithPeer(t, peer.URL)

	// 5 local blobs; pre-mark 2 as already present on the peer.
	owner, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	for i := 0; i < 5; i++ {
		body := []byte("driver blob " + strconv.Itoa(i))
		sha := blossom.SHA256Hex(body)
		if i < 2 {
			present[sha] = true
		}
		if err := d.store.Put(ctx, khatrublossom.BlobDescriptor{
			SHA256: sha, Size: len(body), Type: "text/plain", URL: "l/" + sha, Uploaded: nostr.Now(),
		}, owner, "", body); err != nil {
			t.Fatal(err)
		}
	}

	d.replicateToPeersOnce(ctx, node)

	if uploads != 3 {
		t.Errorf("uploads = %d, want 3 (5 local - 2 already present)", uploads)
	}
	if listCalls < 1 {
		t.Error("driver should have used at least one /list call")
	}
	st, ok := d.getPeerStatus(peer.URL)
	if !ok || st.Present != 5 || st.Total != 5 || !st.Reachable || !st.synced() {
		t.Errorf("status = %+v (synced=%v), want 5/5 reachable synced", st, ok && st.synced())
	}
}

// PeersPoll returns 204 while the status version is unchanged, and the freshly
// rendered Peers section (with the self-poller + climbing %) once it moves.
func TestPeersPollChangeCheck(t *testing.T) {
	d, sessions, pk := ownerDash(t)
	tok := sessions.Adopt(&session.Session{Pubkey: pk})

	// A partial backup: 5 of 10 present -> behind, 50%.
	d.setPeerStatus("https://home.example", peerBackup{Present: 5, Total: 10, Reachable: true})
	ver := d.peerStatVersion()

	poll := func(v int) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/peers-poll?v="+strconv.Itoa(v), nil)
		req.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
		d.PeersPoll(rec, req)
		return rec
	}

	if rec := poll(ver); rec.Code != http.StatusNoContent {
		t.Errorf("poll with current version: status %d, want 204", rec.Code)
	}
	rec := poll(ver - 1) // stale version -> re-render
	if rec.Code != http.StatusOK {
		t.Fatalf("poll with stale version: status %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	// Must be an out-of-band inner refresh with a poller that does NOT self-swap
	// (h-swap="outer" + 204 is what made the section vanish every 10s).
	for _, want := range []string{`id="sb-peers"`, `h-oob="inner"`, `h-swap="none"`, "home box", "50%", "h-get"} {
		if !strings.Contains(body, want) {
			t.Errorf("peers-poll fragment missing %q; body:\n%s", want, body)
		}
	}
	if strings.Contains(body, `h-swap="outer"`) {
		t.Error("peers poller must not self-swap with h-swap=outer (204 would delete the section)")
	}
}
