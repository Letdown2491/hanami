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

func TestRenameFolderModalRenders(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	signerSession(t, sessions)
	d.WithDrive(driveTreeFromLegacy(moveTree(), privatelist.PrivateList{}))

	rec := httptest.NewRecorder()
	d.RenameFolder(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/folder/rename?path=Music/Rock", nil)))
	body := rec.Body.String()
	// The rendered id is the drive node id now, not a bloom-folder: address.
	for _, want := range []string{"/app/folder-rename", "Rename folder", `value="Rock"`, testFolderNodeID("Music/Rock")} {
		if !strings.Contains(body, want) {
			t.Errorf("rename-folder modal missing %q\n%s", want, body)
		}
	}
}

func TestRenameFolderApplyValidation(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	signerSession(t, sessions)
	d.WithDrive(driveTreeFromLegacy(moveTree(), privatelist.PrivateList{}))

	post := func(id, name string) (*httptest.ResponseRecorder, string) {
		form := url.Values{"id": {id}, "name": {name}, "back": {"/"}}.Encode()
		req := httptest.NewRequest(http.MethodPost, "/app/folder-rename", strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		d.RenameFolderApply(rec, authReq(d, req))
		return rec, rec.Body.String()
	}

	// (Dropped legacy-only sub-check: "a non-folder id → 400". The drive handler
	// treats id as a node id; validation happens before the lookup and an unknown
	// id just redirects cleanly, so there's no 400 path.)
	// Empty name → rejected.
	if _, body := post(testFolderNodeID("Music/Rock"), "  "); !strings.Contains(body, "enter a folder name") {
		t.Errorf("empty name should be rejected, got %q", body)
	}
	// Slash in name → rejected (a rename changes only the leaf, not the path).
	if _, body := post(testFolderNodeID("Music/Rock"), "Rock/Live"); !strings.Contains(body, "slashes") {
		t.Errorf("slash in name should be rejected, got %q", body)
	}
	// Renaming to a name that already exists in the same parent → rejected.
	// (Archive and Music are siblings at root; renaming Music to Archive collides.)
	if _, body := post(testFolderNodeID("Music"), "Archive"); !strings.Contains(body, "already exists") {
		t.Errorf("colliding rename should be rejected, got %q", body)
	}
}
