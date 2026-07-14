package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/folders"
	"hanami/internal/privatelist"
	"hanami/internal/session"
	"hanami/internal/signer"
)

const opSha = "aa11223344556677889900aabbccddeeff00112233445566778899aabbccddee"

// signerSession adopts a member session with a local signer and one relay.
func signerSession(t *testing.T, sessions *session.Manager) string {
	t.Helper()
	sk := nostr.GeneratePrivateKey()
	pk, _ := nostr.GetPublicKey(sk)
	sgn, err := signer.NewLocal(sk)
	if err != nil {
		t.Fatal(err)
	}
	sessions.Adopt(&session.Session{Pubkey: pk, Signer: sgn, Relays: []string{"wss://relay.test"}})
	return pk
}

func stubFolders(fs ...folders.Folder) Hydrator {
	return func(context.Context, []string, string, privatelist.DecryptFunc, []byte) ([]folders.Folder, privatelist.PrivateList) {
		return fs, privatelist.PrivateList{}
	}
}

func TestRenameModalInFolder(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	signerSession(t, sessions)
	d.WithHydrator(stubFolders(folders.Folder{
		Identifier: folders.FolderPrefix + "Docs", Path: "Docs", Name: "Docs",
		SHAs: []string{opSha}, Files: []folders.FolderFile{{SHA: opSha, Name: "report.pdf"}},
	}))

	rec := httptest.NewRecorder()
	d.Rename(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/rename?sha="+opSha, nil)))
	body := rec.Body.String()
	for _, want := range []string{`name="name"`, "report.pdf", "/app/rename"} {
		if !strings.Contains(body, want) {
			t.Errorf("rename modal missing %q\n%s", want, body)
		}
	}
}

func TestRenameModalLooseFileAllowed(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	signerSession(t, sessions)
	d.WithHydrator(stubFolders()) // no folders → file is loose

	rec := httptest.NewRecorder()
	d.Rename(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/rename?sha="+opSha, nil)))
	body := rec.Body.String()
	// The name now lives on the file's own reference event, so even a loose file
	// gets a rename input, no "file it in a folder first" detour.
	if !strings.Contains(body, `name="name"`) {
		t.Errorf("loose file should offer a rename input; got\n%s", body)
	}
	if strings.Contains(body, "Move to") {
		t.Error("loose file should no longer be redirected to Move")
	}
}

func TestMoveModalListsFolders(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	signerSession(t, sessions)
	d.WithHydrator(stubFolders(
		folders.Folder{Identifier: folders.FolderPrefix + "Docs", Path: "Docs", Name: "Docs"},
		folders.Folder{Identifier: folders.FolderPrefix + "Pics", Path: "Pics", Name: "Pics", SHAs: []string{opSha}},
	))

	rec := httptest.NewRecorder()
	d.Move(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/move?sha="+opSha+"&path=Docs", nil)))
	body := rec.Body.String()
	for _, want := range []string{"Docs", "Pics", "/app/move", folders.FolderPrefix + "Pics"} {
		if !strings.Contains(body, want) {
			t.Errorf("move modal missing %q\n%s", want, body)
		}
	}
	// Pics already holds the file → its button is disabled ("here").
	if !strings.Contains(body, "here") {
		t.Error("move modal should mark the folder that already holds the file")
	}
}

func TestRenameApplyLooseFileProceeds(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	signerSession(t, sessions)
	d.WithHydrator(stubFolders()) // file in no folder

	req := httptest.NewRequest(http.MethodPost, "/app/rename", strings.NewReader("sha="+opSha+"&name=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	d.RenameApply(rec, authReq(d, req))

	if rec.Code != http.StatusOK {
		t.Fatalf("apply status = %d, want 200", rec.Code)
	}
	// A loose file is no longer rejected, renaming writes its kind:30065 event.
	// (Publishing itself needs a live relay, absent in this harness.)
	if strings.Contains(rec.Body.String(), "in a folder yet") {
		t.Errorf("loose file should no longer be blocked from renaming, got\n%s", rec.Body.String())
	}
}

func TestFolderOpsRequireSigner(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)
	_, _ = sessions.ConnectReadOnly(context.Background(), npub) // read-only, no signer

	rec := httptest.NewRecorder()
	d.Rename(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/rename?sha="+opSha, nil)))
	if rec.Code != http.StatusForbidden {
		t.Errorf("rename without a signer = %d, want 403", rec.Code)
	}
}
