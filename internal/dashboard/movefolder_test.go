package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"hanami/internal/folders"
	"hanami/internal/privatelist"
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
	d.WithDrive(driveTreeFromLegacy(moveTree(), privatelist.PrivateList{}))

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
	d.WithDrive(driveTreeFromLegacy(moveTree(), privatelist.PrivateList{}))

	post := func(id, to string) (*httptest.ResponseRecorder, string) {
		form := url.Values{"id": {id}, "to": {to}, "back": {"/"}}.Encode()
		req := httptest.NewRequest(http.MethodPost, "/app/folder-move", strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		d.MoveFolderApply(rec, authReq(d, req))
		return rec, rec.Body.String()
	}

	// (Dropped legacy-only sub-check: "a non-folder id → 400". The drive handler
	// treats id as a node id; an unknown id simply resolves to no node and redirects
	// cleanly, so there's no 400 path to assert.)
	// Into itself → rejected before any publish.
	if _, body := post(testFolderNodeID("Music/Rock"), "Music/Rock"); !strings.Contains(body, "into itself") {
		t.Errorf("moving into itself should be rejected, got %q", body)
	}
	// Into a descendant → rejected.
	if _, body := post(testFolderNodeID("Music"), "Music/Rock"); !strings.Contains(body, "into itself") {
		t.Errorf("moving into a descendant should be rejected, got %q", body)
	}
	// (Dropped legacy-only sub-check: "a top-level folder moved to root reports
	// already-here". The drive handler has no already-here short-circuit; moving a
	// root folder to root just republishes its node with the same parent.)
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

// In the drive model a move is a single id-based reparent (set A's parent to C),
// so it can NEVER re-address a descendant onto a pre-existing folder the way the
// legacy path-encoded move could: the pre-existing C/A/B nodes are untouched. The
// legacy "overwrite" guard therefore has no drive equivalent; this test now
// asserts the move is NOT spuriously rejected as a collision.
func TestMoveFolderApplyNestedCollision(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	signerSession(t, sessions)
	mk := func(p string) folders.Folder {
		return folders.Folder{Identifier: folders.FolderPrefix + folders.EncodePath(p), Path: p, Name: leafSegment(p)}
	}
	// Moving A (with A/B) into C, where a sparse C/A/B already exists.
	d.WithDrive(driveTreeFromLegacy([]folders.Folder{mk("A"), mk("A/B"), mk("C"), mk("C/A/B")}, privatelist.PrivateList{}))

	form := url.Values{"id": {testFolderNodeID("A")}, "to": {"C"}, "back": {"/"}}.Encode()
	req := httptest.NewRequest(http.MethodPost, "/app/folder-move", strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	d.MoveFolderApply(rec, authReq(d, req))
	// The drive move is accepted (it proceeds to publish, which fails only on the
	// absent relay pool in this harness); it must never surface the legacy
	// "overwrite"/collision rejection.
	if body := rec.Body.String(); strings.Contains(body, "overwrite") {
		t.Errorf("drive move must not raise a legacy nested-collision error, got %q", body)
	}
}
