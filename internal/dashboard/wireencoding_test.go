package dashboard

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/blobstore"
	"hanami/internal/blossom"
	"hanami/internal/config"
	"hanami/internal/server"
	"hanami/internal/session"
)

// A Base64url token (BUD-11's form) must work through the whole stack: on the
// endpoints hanami owns, and on DELETE, which khatru finishes with a decoder that
// only reads standard base64.
func TestURLSafeTokensWorkOnTheWire(t *testing.T) {
	sk := nostr.GeneratePrivateKey()
	pk, _ := nostr.GetPublicKey(sk)
	npub, _ := nip19.EncodePublicKey(pk)

	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")
	toml := "data_dir = \"" + filepath.ToSlash(dir) + "\"\nservice_url = \"http://local\"\n" +
		"owner_npub = \"" + npub + "\"\nallow_public_reads = true\n"
	if err := os.WriteFile(p, []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	store, err := blobstore.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d := New(cfg, store, sessions, nil)
	relay, bl := server.New(cfg, store)
	srv := httptest.NewServer(Wrap(relay, d))
	t.Cleanup(srv.Close)
	bl.ServiceURL = srv.URL

	send := func(method, path, verb, sha, body string) int {
		t.Helper()
		ev := nostr.Event{
			// "???>>>" forces characters that differ between the two alphabets.
			Kind: 24242, CreatedAt: nostr.Now(), Content: "???>>>???>>>",
			Tags: nostr.Tags{{"t", verb}, {"x", sha}, {"expiration", strconv.FormatInt(int64(nostr.Now())+60, 10)}},
		}
		if err := ev.Sign(sk); err != nil {
			t.Fatal(err)
		}
		j, err := json.Marshal(&ev)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Nostr "+base64.RawURLEncoding.EncodeToString(j))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode/100 != 2 {
			t.Logf("%s %s: %s", method, path, res.Header.Get("X-Reason"))
		}
		return res.StatusCode
	}

	for _, verb := range []string{"upload", "media"} {
		body := "sent to /" + verb
		sha := blossom.SHA256Hex([]byte(body))
		if code := send(http.MethodPut, "/"+verb, verb, sha, body); code/100 != 2 || !store.Has(sha) {
			t.Fatalf("PUT /%s = %d, stored = %v", verb, code, store.Has(sha))
		}
		if code := send(http.MethodDelete, "/"+sha, "delete", sha, ""); code/100 != 2 || store.Has(sha) {
			t.Fatalf("DELETE after /%s = %d, still stored = %v", verb, code, store.Has(sha))
		}
	}
}
