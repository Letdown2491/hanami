package dashboard

import (
	"testing"

	"hanami/internal/drive"
	"hanami/internal/library"
	"hanami/internal/privatelist"
)

func TestDriveModel(t *testing.T) {
	tree := drive.BuildTree(map[string]drive.Node{
		"fa":  {Type: drive.TypeFolder, Name: "Docs", Parent: drive.Root},
		"fb":  {Type: drive.TypeFolder, Name: "Work", Parent: "fa"},
		"pub": {Type: drive.TypeFile, Name: "pic.jpg", Parent: "fa", Public: true, BlobHash: "h_pub", MIME: "image/jpeg"},
		"prv": {Type: drive.TypeFile, Name: "secret.pdf", Parent: "fb", BlobHash: "h_prv", MIME: "application/pdf", Size: 2048, BlobKey: "K==", BlobNonce: "N=="},
		"orp": {Type: drive.TypeFile, Name: "loose.txt", Parent: "gone", BlobHash: "h_orp"}, // orphan -> root
	})

	fl, priv, pubMeta := driveModel(tree)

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

	// Public meta: just the public blob, carrying its name + mime.
	if len(pubMeta) != 1 || pubMeta["h_pub"].Name != "pic.jpg" || pubMeta["h_pub"].Type != "image/jpeg" {
		t.Errorf("public meta = %+v, want {h_pub: pic.jpg image/jpeg}", pubMeta)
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
	fl, priv, pubMeta := driveModel(nil)
	if len(fl) != 0 || len(priv.Entries) != 0 || len(pubMeta) != 0 {
		t.Error("nil tree should yield empty model")
	}
}

// keepDriveBlobs keeps only /list items the drive knows (public hashes + private
// ciphertext hashes); an unindexed blob (no drive node) is dropped from the view.
func TestKeepDriveBlobs(t *testing.T) {
	lib := library.Library{Items: []library.Item{
		{SHA256: "pub"},   // public drive file -> kept
		{SHA256: "prv"},   // private ciphertext -> kept
		{SHA256: "extra"}, // uploaded by another client, no node -> unindexed, dropped
	}}
	priv := privatelist.PrivateList{Entries: []privatelist.PrivateEntry{{SHA256: "prv"}}}
	public := map[string]bool{"pub": true}

	got, unindexed := keepDriveBlobs(lib, priv, public)
	if len(got.Items) != 2 || got.TotalBlobs != 2 {
		t.Fatalf("kept %d items (TotalBlobs %d), want 2", len(got.Items), got.TotalBlobs)
	}
	if len(unindexed) != 1 || unindexed[0].SHA256 != "extra" {
		t.Errorf("unindexed = %+v, want [extra]", unindexed)
	}
	for _, it := range got.Items {
		if it.SHA256 == "extra" {
			t.Error("unindexed blob should have been dropped from the main view")
		}
	}
}
