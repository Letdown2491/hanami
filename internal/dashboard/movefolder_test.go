package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"hanami/internal/folders"
	"hanami/internal/session"
)

// folderID is the on-wire d-tag identifier for a folder path.
func folderID(path string) string { return folders.FolderPrefix + folders.EncodePath(path) }

// tree is the folder set used across the move-folder tests:
//
//	Music
//	  Music/Rock
//	    Music/Rock/Live
//	Archive
//	Photos
func moveTree() []folders.Folder {
	mk := func(path string) folders.Folder {
		return folders.Folder{Identifier: folders.FolderPrefix + folders.EncodePath(path), Path: path, Name: leafSegment(path)}
	}
	return []folders.Folder{mk("Music"), mk("Music/Rock"), mk("Music/Rock/Live"), mk("Archive"), mk("Photos")}
}

func TestFolderMoveTargetsExclusions(t *testing.T) {
	got := folderMoveTargets(moveTree(), "Music/Rock")
	var paths []string
	for _, tgt := range got {
		paths = append(paths, tgt.Path)
	}
	joined := strings.Join(paths, ",")
	// Excluded: the folder itself, its descendant, and its current parent (Music).
	for _, bad := range []string{"Music/Rock", "Music/Rock/Live", "Music"} {
		for _, p := range paths {
			if p == bad {
				t.Errorf("target list must exclude %q (got %s)", bad, joined)
			}
		}
	}
	// Present: unrelated folders.
	for _, want := range []string{"Archive", "Photos"} {
		found := false
		for _, p := range paths {
			if p == want {
				found = true
			}
		}
		if !found {
			t.Errorf("target list should include %q (got %s)", want, joined)
		}
	}
}

func TestMoveFolderModalRenders(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	signerSession(t, sessions)
	d.WithHydrator(stubFolders(moveTree()...))

	rec := httptest.NewRecorder()
	d.MoveFolder(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/folder/move?path=Music/Rock", nil)))
	body := rec.Body.String()
	for _, want := range []string{"/app/folder-move", "Move folder", "Archive", "top level"} {
		if !strings.Contains(body, want) {
			t.Errorf("move-folder modal missing %q\n%s", want, body)
		}
	}
	// The moved folder's subtree and its parent must not appear as destinations
	// (the "to" hidden input carries the destination-parent path).
	for _, bad := range []string{`name="to" value="Music/Rock/Live"`, `name="to" value="Music"`, `name="to" value="Music/Rock"`} {
		if strings.Contains(body, bad) {
			t.Errorf("modal offered an invalid destination (%s)\n%s", bad, body)
		}
	}
}

func TestMoveFolderModalTopLevelHasNoRootRow(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	signerSession(t, sessions)
	d.WithHydrator(stubFolders(moveTree()...))

	rec := httptest.NewRecorder()
	d.MoveFolder(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/folder/move?path=Archive", nil)))
	if strings.Contains(rec.Body.String(), "top level") {
		t.Error("a top-level folder should not offer a redundant move-to-root row")
	}
}

func TestMoveFolderApplyValidation(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	signerSession(t, sessions)
	d.WithHydrator(stubFolders(moveTree()...))

	post := func(id, to string) (*httptest.ResponseRecorder, string) {
		form := url.Values{"id": {id}, "to": {to}, "back": {"/"}}.Encode()
		req := httptest.NewRequest(http.MethodPost, "/app/folder-move", strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		d.MoveFolderApply(rec, authReq(d, req))
		return rec, rec.Body.String()
	}

	// Not a folder id → 400.
	if rec, _ := post("nope", ""); rec.Code != http.StatusBadRequest {
		t.Errorf("bad id = %d, want 400", rec.Code)
	}
	// Into itself → rejected before any publish.
	if _, body := post(folderID("Music/Rock"), "Music/Rock"); !strings.Contains(body, "into itself") {
		t.Errorf("moving into itself should be rejected, got %q", body)
	}
	// Into a descendant → rejected.
	if _, body := post(folderID("Music"), "Music/Rock"); !strings.Contains(body, "into itself") {
		t.Errorf("moving into a descendant should be rejected, got %q", body)
	}
	// A top-level folder "moved" back to root is already where it would land.
	if _, body := post(folderID("Photos"), ""); !strings.Contains(body, "already here") {
		t.Errorf("moving a top-level folder to root should report already-here, got %q", body)
	}
}

func TestServerLabelFallsBackToHost(t *testing.T) {
	names := map[string]string{"https://blossom.primal.net": "Primal"}
	if got := serverLabel(names, "https://blossom.primal.net/"); got != "Primal" {
		t.Errorf("named server = %q, want Primal", got)
	}
	if got := serverLabel(names, "https://blossom.nostr.build"); got != "blossom.nostr.build" {
		t.Errorf("unnamed server should fall back to hostname, got %q", got)
	}
}

// A move must not re-address a descendant onto a pre-existing (sparse) folder.
func TestMoveFolderApplyNestedCollision(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	signerSession(t, sessions)
	mk := func(p string) folders.Folder {
		return folders.Folder{Identifier: folders.FolderPrefix + folders.EncodePath(p), Path: p, Name: leafSegment(p)}
	}
	// Moving A (with A/B) into C would re-address A/B onto the pre-existing C/A/B.
	d.WithHydrator(stubFolders(mk("A"), mk("A/B"), mk("C"), mk("C/A/B")))

	form := url.Values{"id": {folderID("A")}, "to": {"C"}, "back": {"/"}}.Encode()
	req := httptest.NewRequest(http.MethodPost, "/app/folder-move", strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	d.MoveFolderApply(rec, authReq(d, req))
	if body := rec.Body.String(); !strings.Contains(body, "overwrite") {
		t.Errorf("nested collision should be rejected, got %q", body)
	}
}
