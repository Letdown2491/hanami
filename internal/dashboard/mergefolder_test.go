package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"hanami/internal/privatelist"
	"hanami/internal/session"
)

// Merge targets exclude only the source's own subtree — unlike move, the current
// parent IS a valid destination, and the root is never offered.
func TestFolderMergeTargets(t *testing.T) {
	got := folderMergeTargets(moveTree(), "Music/Rock")
	var paths []string
	for _, tgt := range got {
		paths = append(paths, tgt.Path)
	}
	joined := strings.Join(paths, ",")

	// Present: the current parent (Music) and unrelated folders.
	for _, want := range []string{"Music", "Archive", "Photos"} {
		found := false
		for _, p := range paths {
			if p == want {
				found = true
			}
		}
		if !found {
			t.Errorf("merge targets should include %q (got %s)", want, joined)
		}
	}
	// Excluded: itself and its descendant (and the root never appears).
	for _, bad := range []string{"Music/Rock", "Music/Rock/Live", ""} {
		for _, p := range paths {
			if p == bad {
				t.Errorf("merge targets must exclude %q (got %s)", bad, joined)
			}
		}
	}
}

func TestMergeFolderModalRenders(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	signerSession(t, sessions)
	d.WithDrive(driveTreeFromLegacy(moveTree(), privatelist.PrivateList{}))

	rec := httptest.NewRecorder()
	d.MergeFolder(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/folder/merge?path=Music/Rock", nil)))
	body := rec.Body.String()
	for _, want := range []string{"/app/folder-merge", "Merge folder", `name="to" value="Music"`, `name="to" value="Archive"`} {
		if !strings.Contains(body, want) {
			t.Errorf("merge-folder modal missing %q\n%s", want, body)
		}
	}
	// No root ("top level") row, and never the subtree as a destination.
	for _, bad := range []string{"top level", `name="to" value="Music/Rock"`, `name="to" value="Music/Rock/Live"`} {
		if strings.Contains(body, bad) {
			t.Errorf("merge modal offered an invalid destination (%s)\n%s", bad, body)
		}
	}
}

func TestMergeFolderApplyValidation(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	signerSession(t, sessions)
	d.WithDrive(driveTreeFromLegacy(moveTree(), privatelist.PrivateList{}))

	post := func(id, to string) (*httptest.ResponseRecorder, string) {
		form := url.Values{"id": {id}, "to": {to}, "back": {"/"}}.Encode()
		req := httptest.NewRequest(http.MethodPost, "/app/folder-merge", strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		d.MergeFolderApply(rec, authReq(d, req))
		return rec, rec.Body.String()
	}

	// (Dropped legacy-only sub-check: "a non-folder id → 400". The drive handler
	// treats id as a node id; an unknown id resolves to no source folder and
	// redirects cleanly, so there's no 400 path to assert.)
	// No destination chosen → rejected before any publish.
	if _, body := post(testFolderNodeID("Music/Rock"), ""); !strings.Contains(body, "Choose a folder") {
		t.Errorf("missing destination should be rejected, got %q", body)
	}
	// Into itself → rejected.
	if _, body := post(testFolderNodeID("Music/Rock"), "Music/Rock"); !strings.Contains(body, "into itself") {
		t.Errorf("merging into itself should be rejected, got %q", body)
	}
	// Into a descendant → rejected.
	if _, body := post(testFolderNodeID("Music"), "Music/Rock"); !strings.Contains(body, "into itself") {
		t.Errorf("merging into a descendant should be rejected, got %q", body)
	}
	// Destination that no longer exists → rejected.
	if _, body := post(testFolderNodeID("Music/Rock"), "Nope"); !strings.Contains(body, "no longer exists") {
		t.Errorf("nonexistent destination should be rejected, got %q", body)
	}
}
