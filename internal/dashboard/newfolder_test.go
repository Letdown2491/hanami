package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/folders"
	"hanami/internal/session"
)

func TestNewFolderModalRenders(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	signerSession(t, sessions)
	d.WithHydrator(stubFolders())

	rec := httptest.NewRecorder()
	d.NewFolder(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/folder/new?path=Images", nil)))
	body := rec.Body.String()
	for _, want := range []string{`name="name"`, "/app/folder-new", "Images", `name="path" value="Images"`} {
		if !strings.Contains(body, want) {
			t.Errorf("new-folder modal missing %q\n%s", want, body)
		}
	}
}

func TestNewFolderApplyValidation(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	signerSession(t, sessions)
	d.WithHydrator(stubFolders(folders.Folder{Identifier: folders.FolderPrefix + "Docs", Path: "Docs", Name: "Docs"}))

	post := func(form string) string {
		req := httptest.NewRequest(http.MethodPost, "/app/folder-new", strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		d.NewFolderApply(rec, authReq(d, req))
		return rec.Body.String()
	}
	if !strings.Contains(post("name=&path="), "name") {
		t.Error("empty name should be rejected")
	}
	if !strings.Contains(post("name=a%2Fb&path="), "slashes") {
		t.Error("slashes in name should be rejected")
	}
	if !strings.Contains(post("name=Docs&path="), "already exists") {
		t.Error("duplicate folder should be rejected")
	}
}

func TestDeleteFolderBadIDAndMissing(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	signerSession(t, sessions)
	d.WithHydrator(stubFolders())

	// Not a folder id → 400.
	req := httptest.NewRequest(http.MethodPost, "/app/folder-delete", strings.NewReader("id=nope"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	d.DeleteFolder(rec, authReq(d, req))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("bad id = %d, want 400", rec.Code)
	}

	// Well-formed id but folder absent → helm redirect (already gone), no error.
	req2 := httptest.NewRequest(http.MethodPost, "/app/folder-delete", strings.NewReader("id="+folders.FolderPrefix+"Ghost&back=/"))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec2 := httptest.NewRecorder()
	d.DeleteFolder(rec2, authReq(d, req2))
	if rec2.Header().Get("H-Redirect") == "" {
		t.Error("deleting an absent folder should still redirect cleanly")
	}
}

func TestFolderDeletionSuppression(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())

	f := folders.Folder{Identifier: folders.FolderPrefix + "Docs", Path: "Docs"}
	addr := f.Address(pk)
	got := d.filterDeleted(pk, []folders.Folder{f})
	if len(got) != 1 {
		t.Fatal("folder should be present before deletion")
	}
	d.markFolderDeleted(addr)
	if len(d.filterDeleted(pk, []folders.Folder{f})) != 0 {
		t.Error("deleted folder should be suppressed after markFolderDeleted")
	}
}
