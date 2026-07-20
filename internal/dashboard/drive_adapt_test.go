package dashboard

import (
	"testing"

	"hanami/internal/drive"
)

func TestDriveModel(t *testing.T) {
	tree := drive.BuildTree(map[string]drive.Node{
		"fa":  {Type: drive.TypeFolder, Name: "Docs", Parent: drive.Root},
		"fb":  {Type: drive.TypeFolder, Name: "Work", Parent: "fa"},
		"pub": {Type: drive.TypeFile, Name: "pic.jpg", Parent: "fa", Public: true, BlobHash: "h_pub", MIME: "image/jpeg"},
		"prv": {Type: drive.TypeFile, Name: "secret.pdf", Parent: "fb", BlobHash: "h_prv", MIME: "application/pdf", Size: 2048, BlobKey: "K==", BlobNonce: "N=="},
		"orp": {Type: drive.TypeFile, Name: "loose.txt", Parent: "gone", BlobHash: "h_orp"}, // orphan -> root
	})

	fl, priv, public := driveModel(tree)

	// Folders: Docs (holds the public pic) and Work (holds the private pdf).
	byPath := map[string]struct {
		name string
		shas []string
	}{}
	for _, f := range fl {
		byPath[f.Path] = struct {
			name string
			shas []string
		}{f.Name, f.SHAs}
	}
	if len(fl) != 2 {
		t.Fatalf("want 2 folders, got %d: %+v", len(fl), fl)
	}
	if d := byPath["Docs"]; d.name != "Docs" || len(d.shas) != 1 || d.shas[0] != "h_pub" {
		t.Errorf("Docs folder = %+v", d)
	}
	if w := byPath["Docs/Work"]; w.name != "Work" || len(w.shas) != 1 || w.shas[0] != "h_prv" {
		t.Errorf("Work folder = %+v", w)
	}

	// Public set: just the public blob.
	if len(public) != 1 || !public["h_pub"] {
		t.Errorf("public hashes = %v, want {h_pub}", public)
	}

	// Private entries: the nested one keeps its folder path + key; the orphan sits
	// at root (empty FolderPath). Key/nonce pass straight through.
	var nested, orphan *struct {
		folder, key, iv string
	}
	for _, e := range priv.Entries {
		row := &struct{ folder, key, iv string }{e.FolderPath, "", ""}
		if e.Encryption != nil {
			row.key, row.iv = e.Encryption.Key, e.Encryption.IV
		}
		switch e.SHA256 {
		case "h_prv":
			nested = row
		case "h_orp":
			orphan = row
		}
	}
	if nested == nil || nested.folder != "Docs/Work" || nested.key != "K==" || nested.iv != "N==" {
		t.Errorf("nested private entry = %+v", nested)
	}
	if orphan == nil || orphan.folder != "" {
		t.Errorf("orphan private entry should sit at root, got %+v", orphan)
	}
}

func TestDriveModelNilTree(t *testing.T) {
	fl, priv, public := driveModel(nil)
	if len(fl) != 0 || len(priv.Entries) != 0 || len(public) != 0 {
		t.Error("nil tree should yield empty model")
	}
}
