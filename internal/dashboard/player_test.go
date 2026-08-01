package dashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"hanami/internal/session"
)

// newDash builds a dashboard with a real (offline) session manager; testDash
// panics on a nil one.
func newDash(t *testing.T) *Dashboard {
	t.Helper()
	d, _ := testDash(t, session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }))
	return d
}

// The bar has to be in the SHARED foot, not the library template. Playback
// continues across navigation, so every page you can land on must be able to draw
// it. If it ever moves into one page's template, the bar vanishes the moment you
// open settings while a track is playing.
func TestPlayerBarIsInTheSharedFoot(t *testing.T) {
	for _, want := range []string{
		`id="player"`,
		`class="pl-toggle"`,
		`class="pl-name"`,
		`class="pl-seek"`,
		`hidden`,                          // never visible until player.js loads a track
		`<script src="/player.js" defer>`, // and the script that drives it
	} {
		if !strings.Contains(helmFoot, want) {
			t.Errorf("shared foot missing %q", want)
		}
	}
}

// player.js must be reachable, and as JavaScript: the CSP is script-src 'self',
// so a wrong content type is the difference between a working player and a
// silently blocked one.
func TestServePlayerJS(t *testing.T) {
	d := newDash(t)
	rec := httptest.NewRecorder()
	d.ServePlayerJS(rec, httptest.NewRequest(http.MethodGet, "/player.js", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /player.js = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Errorf("content-type = %q, want javascript", ct)
	}
	if !strings.Contains(rec.Body.String(), "new Audio()") {
		t.Error("served body is not player.js")
	}
}

// The action menu offers Play for audio and only for audio, and hands the player
// the same session-gated serve URL the rest of the UI uses (/blob for public,
// /app/private-blob for private), so encrypted tracks play without a special case.
func TestActionMenuPlayEntry(t *testing.T) {
	d := newDash(t)

	render := func(it fileItem) string {
		t.Helper()
		var buf bytes.Buffer
		if err := d.library.ExecuteTemplate(&buf, "actionbar", it); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}

	audio := render(fileItem{
		Sha: strings.Repeat("a", 64), Name: "song.mp3", Kind: "audio",
		Open: "/blob?sha=" + strings.Repeat("a", 64),
	})
	for _, want := range []string{
		`data-play="/blob?sha=` + strings.Repeat("a", 64) + `"`,
		`data-play-name="song.mp3"`,
		`>Play<`,
	} {
		if !strings.Contains(audio, want) {
			t.Errorf("audio action menu missing %q\n%s", want, audio)
		}
	}

	priv := render(fileItem{
		Sha: strings.Repeat("b", 64), Name: "secret.flac", Kind: "audio", Private: true,
		Open: "/app/private-blob?sha=" + strings.Repeat("b", 64),
	})
	if !strings.Contains(priv, `data-play="/app/private-blob?sha=`) {
		t.Errorf("private audio must play through the decrypting serve path\n%s", priv)
	}

	for _, kind := range []string{"image", "video", "doc", "file"} {
		if got := render(fileItem{Sha: strings.Repeat("c", 64), Name: "x", Kind: kind}); strings.Contains(got, "data-play") {
			t.Errorf("kind %q must not offer Play", kind)
		}
	}
}

// The queue is built from the FULL item list, before the page window, so a folder
// with more than pageSize tracks queues completely. It must keep view order (that
// is the play order), skip folders, and stay empty for views with no audio so those
// pages carry no payload at all.
func TestAudioQueueJSON(t *testing.T) {
	items := []fileItem{
		{Name: "Albums", Kind: "folder", IsFolder: true},
		{Sha: "a", Name: "One.mp3", Kind: "audio", Open: "/blob?sha=a"},
		{Sha: "i", Name: "cover.png", Kind: "image", Open: "/blob?sha=i"},
		{Sha: "b", Name: "Two.flac", Kind: "audio", Open: "/app/private-blob?sha=b"},
	}
	var got []queueTrack
	if err := json.Unmarshal([]byte(audioQueueJSON(items)), &got); err != nil {
		t.Fatalf("queue is not valid json: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("queued %d tracks, want 2 (audio only, no folders)", len(got))
	}
	if got[0].Name != "One.mp3" || got[1].Name != "Two.flac" {
		t.Errorf("view order not preserved: %+v", got)
	}
	// Private tracks queue through the decrypting serve path, no special case. The
	// URL is also the queue's identity, which is why no sha field is carried.
	if got[1].URL != "/app/private-blob?sha=b" {
		t.Errorf("private track url = %q", got[1].URL)
	}
	if q := audioQueueJSON([]fileItem{{Name: "notes.txt", Kind: "doc"}}); q != "" {
		t.Errorf("a view with no audio must emit nothing, got %q", q)
	}
}

// player.js is served as an opaque asset, so nothing in the Go build or test suite
// can see a fault inside it: a ReferenceError there compiles, vets, passes every
// test, and ships a player that is dead on load. That happened twice while it was
// being written. This runs the real file under a stub DOM in node and drives the
// behaviours that matter.
//
// Skipped when node is absent, so it is a bonus for anyone who has it rather than a
// new build dependency for a Go project.
func TestPlayerJSBehaviour(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; skipping the player.js behavioural test")
	}
	cmd := exec.Command(node, filepath.Join("testdata", "player_smoke.mjs"),
		filepath.Join("assets", "player.js"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("player.js behaviour check failed: %v\n%s", err, out)
	}
	t.Logf("\n%s", out)
}
