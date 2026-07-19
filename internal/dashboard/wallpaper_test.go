package dashboard

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	khatrublossom "github.com/fiatjaf/khatru/blossom"
	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/session"
)

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 128, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// prefsCookieValue builds a hanami_prefs cookie carrying the given wallpaper sha.
func prefsCookieValue(wp string) string {
	return (url.Values{"view": {"icons"}, "sort": {"name"}, "dir": {"asc"},
		"gthumb": {"1"}, "lthumb": {"1"}, "strip": {"1"}, "wp": {wp}}).Encode()
}

func TestWallpaperPrefRoundTrip(t *testing.T) {
	sha := "abababababababababababababababababababababababababababababababab"
	rec := httptest.NewRecorder()
	writePrefs(rec, uiPrefs{View: "list", Sort: "size", Dir: "desc", Wallpaper: sha})
	setCookie := rec.Header().Get("Set-Cookie")
	if !strings.Contains(setCookie, "wp="+sha) {
		t.Fatalf("writePrefs didn't persist the wallpaper: %s", setCookie)
	}
	// A well-formed cookie round-trips; a non-sha value is rejected on read.
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(&http.Cookie{Name: prefsCookie, Value: prefsCookieValue(sha)})
	if got := readPrefs(r).Wallpaper; got != sha {
		t.Errorf("readPrefs wallpaper = %q, want %q", got, sha)
	}
	r2 := httptest.NewRequest(http.MethodGet, "/", nil)
	r2.AddCookie(&http.Cookie{Name: prefsCookie, Value: prefsCookieValue("not-a-sha")})
	if got := readPrefs(r2).Wallpaper; got != "" {
		t.Errorf("readPrefs should drop a malformed wallpaper sha, got %q", got)
	}
}

func TestSetAndClearWallpaper(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)
	readonlySession(t, sessions, npub)

	sha := "cdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcd"

	post := func(handler http.HandlerFunc, form string, helm bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/app/wallpaper", strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if helm {
			req.Header.Set("H-Request", "true")
		}
		rec := httptest.NewRecorder()
		handler(rec, authReq(d, req))
		return rec
	}

	// Set over helm: the sha lands in the cookie and helm gets an H-Redirect.
	rec := post(d.SetWallpaper, "sha="+sha+"&back=/", true)
	if !strings.Contains(rec.Header().Get("Set-Cookie"), "wp="+sha) {
		t.Fatalf("SetWallpaper didn't store the sha: %s", rec.Header().Get("Set-Cookie"))
	}
	if rec.Header().Get("H-Redirect") == "" {
		t.Error("SetWallpaper over helm should return an H-Redirect")
	}

	// A malformed sha is rejected.
	if rec := post(d.SetWallpaper, "sha=nope", true); rec.Code != http.StatusBadRequest {
		t.Errorf("SetWallpaper bad sha = %d, want 400", rec.Code)
	}

	// Clear as a plain settings form: cookie wp cleared, real 303 redirect.
	rec = post(d.ClearWallpaper, "back=/settings?p=appearance", false)
	if c := rec.Header().Get("Set-Cookie"); strings.Contains(c, "wp="+sha) {
		t.Errorf("ClearWallpaper left the sha in the cookie: %s", c)
	}
	if rec.Code != http.StatusSeeOther {
		t.Errorf("ClearWallpaper plain form = %d, want 303", rec.Code)
	}
}

func TestWallpaperEndpointServesResizedJPEG(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, store := testDash(t, sessions)
	ctx := context.Background()

	// A tall image, larger than wallpaperMax, so it must be scaled down.
	img := pngBytes(t, 100, wallpaperMax+400)
	imgSHA := "11111111111111111111111111111111111111111111111111111111111111ff"
	if err := store.StoreBlob(ctx, imgSHA, "", img); err != nil {
		t.Fatal(err)
	}
	// A non-image blob under a different sha.
	txtSHA := "2222222222222222222222222222222222222222222222222222222222222222"
	if err := store.StoreBlob(ctx, txtSHA, "", []byte("not an image")); err != nil {
		t.Fatal(err)
	}
	if err := store.Keep(ctx, khatrublossom.BlobDescriptor{SHA256: imgSHA, Size: len(img)}, "pk"); err != nil {
		t.Fatal(err)
	}

	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)
	readonlySession(t, sessions, npub)

	rec := httptest.NewRecorder()
	d.Wallpaper(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/wallpaper?sha="+imgSHA, nil)))
	if rec.Code != http.StatusOK {
		t.Fatalf("wallpaper endpoint = %d, want 200", rec.Code)
	}
	out := rec.Body.Bytes()
	cfg, format, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("served body is not a decodable image: %v", err)
	}
	if format != "jpeg" {
		t.Errorf("served format = %q, want jpeg", format)
	}
	if cfg.Height > wallpaperMax {
		t.Errorf("served height %d exceeds cap %d (not resized)", cfg.Height, wallpaperMax)
	}

	// A non-image is refused, not served as a background.
	rec2 := httptest.NewRecorder()
	d.Wallpaper(rec2, authReq(d, httptest.NewRequest(http.MethodGet, "/wallpaper?sha="+txtSHA, nil)))
	if rec2.Code != http.StatusUnsupportedMediaType {
		t.Errorf("non-image wallpaper = %d, want 415", rec2.Code)
	}
}

func TestWallpaperRendersInShell(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	d.WithHydrator(stubFolders())
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)
	readonlySession(t, sessions, npub)

	sha := "0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f0f"
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "text/html")
	req.AddCookie(&http.Cookie{Name: prefsCookie, Value: prefsCookieValue(sha)})
	rec := httptest.NewRecorder()
	d.ServeIndex(rec, authReq(d, req))

	body := rec.Body.String()
	if !strings.Contains(body, "/wallpaper?sha="+sha) {
		t.Errorf("shell should inject the wallpaper background for the set sha\n%s", body[:min(600, len(body))])
	}
}
