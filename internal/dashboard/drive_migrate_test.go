package dashboard

import (
	"fmt"
	"testing"

	"hanami/internal/drive"
	"hanami/internal/folders"
	"hanami/internal/library"
	"hanami/internal/privatelist"
)

func counterID() func() string {
	n := 0
	return func() string { n++; return fmt.Sprintf("id%d", n) }
}

func TestPlanMigration(t *testing.T) {
	folderList := []folders.Folder{
		{Path: "Docs", Name: "Docs", SHAs: []string{"hpub"}, SharePolicy: "none"},
		{Path: "Docs/Work", Name: "Work", SHAs: []string{"hprv"}},
	}
	size := int64(2048)
	priv := privatelist.PrivateList{Entries: []privatelist.PrivateEntry{
		{SHA256: "hprv", Name: "secret.pdf", Type: "application/pdf", Size: &size, FolderPath: "Docs/Work",
			Encryption: &privatelist.Encryption{Algorithm: "aes-gcm", Key: "K==", IV: "N=="}},
	}}
	pubItems := []library.Item{{SHA256: "hpub", Size: 10, Type: "image/jpeg"}}
	pubMeta := map[string]privatelist.FileMeta{"hpub": {Name: "pic.jpg", Dim: "800x600"}}

	folderPlans, files := planMigration(folderList, priv, pubItems, pubMeta, counterID())

	// Two folders, parent-first: Docs (root) then Work (under Docs).
	if len(folderPlans) != 2 {
		t.Fatalf("want 2 folder plans, got %d: %+v", len(folderPlans), folderPlans)
	}
	docs, work := folderPlans[0], folderPlans[1]
	if docs.Node.Name != "Docs" || docs.Node.Parent != drive.Root {
		t.Errorf("Docs = %+v", docs)
	}
	if docs.Node.SharePolicy != "none" {
		t.Errorf("Docs share policy not carried: %q", docs.Node.SharePolicy)
	}
	if work.Node.Name != "Work" || work.Node.Parent != docs.ID {
		t.Errorf("Work should be under Docs: %+v", work)
	}

	// Files: private under Work with its key; public under Docs, named.
	var prv, pub *drive.Node
	for i := range files {
		switch files[i].BlobHash {
		case "hprv":
			prv = &files[i]
		case "hpub":
			pub = &files[i]
		}
	}
	if prv == nil || prv.Public || prv.Parent != work.ID || prv.BlobKey != "K==" || prv.BlobNonce != "N==" || prv.Name != "secret.pdf" {
		t.Errorf("private file node = %+v", prv)
	}
	if pub == nil || !pub.Public || pub.Parent != docs.ID || pub.Name != "pic.jpg" || pub.Dim != "800x600" {
		t.Errorf("public file node = %+v", pub)
	}
}

// REPRO (prod 0.8.0): a public file that is a member of a folder (and has kind:30065
// metadata) but is MISSING from /list, e.g. the signed /list failed mid-migration
// ("browser signer not connected"), must still migrate into its folder from folder
// membership. Otherwise the folder migrates empty and the files are stranded (the
// top-level Logos bug).
func TestPlanMigrationFolderedPublicMissingFromList(t *testing.T) {
	folderList := []folders.Folder{
		{Path: "Logos", Name: "Logos", SHAs: []string{"logo1", "logo2"}},
	}
	var pubItems []library.Item // /list returned nothing (it failed during migration)
	sz := int64(1024)
	pubMeta := map[string]privatelist.FileMeta{
		"logo1": {SHA256: "logo1", Name: "a.png", Type: "image/png", Size: &sz, Servers: []string{"https://s"}},
		"logo2": {SHA256: "logo2", Name: "b.png", Type: "image/png", Size: &sz, Servers: []string{"https://s"}},
	}
	folderPlans, files := planMigration(folderList, privatelist.PrivateList{}, pubItems, pubMeta, counterID())
	if len(folderPlans) != 1 {
		t.Fatalf("want the Logos folder, got %+v", folderPlans)
	}
	logos := folderPlans[0]
	got := 0
	for _, f := range files {
		if f.Public && f.Parent == logos.ID {
			got++
		}
	}
	if got != 2 {
		t.Errorf("foldered public files missing from /list should still migrate into their folder; got %d nodes, want 2", got)
	}
}

// P0: a private file's server hints and a public file's placement/timestamp are
// preserved through the migration (so a private blob on a since-removed server
// stays locatable, and public upload dates + sort order survive).
func TestPlanMigrationPreservesServersAndTime(t *testing.T) {
	priv := privatelist.PrivateList{Entries: []privatelist.PrivateEntry{
		{SHA256: "hprv", Name: "s.pdf", FolderPath: "", Servers: []string{"https://a.example", "https://b.example"},
			Encryption: &privatelist.Encryption{Key: "K", IV: "N"}},
	}}
	pubItems := []library.Item{{SHA256: "hpub", Servers: []string{"https://c.example"}, Uploaded: 1700}}

	_, files := planMigration(nil, priv, pubItems, nil, counterID())
	var prv, pub *drive.Node
	for i := range files {
		switch files[i].BlobHash {
		case "hprv":
			prv = &files[i]
		case "hpub":
			pub = &files[i]
		}
	}
	if prv == nil || len(prv.Servers) != 2 || prv.Servers[0] != "https://a.example" {
		t.Errorf("private server hints not preserved: %+v", prv)
	}
	if pub == nil || len(pub.Servers) != 1 || pub.UploadedAt != 1700 {
		t.Errorf("public placement/timestamp not preserved: %+v", pub)
	}
}

// SECURITY: a private ciphertext on /list (stored as octet-stream) whose private
// entry failed to load must NOT be migrated as a public node, that would leak it.
func TestPlanMigrationSkipsOctetStreamAsPublic(t *testing.T) {
	pubItems := []library.Item{
		{SHA256: "cipher", Type: "application/octet-stream"}, // a private ciphertext
		{SHA256: "realpub", Type: "image/png"},               // a genuine public file
	}
	_, files := planMigration(nil, privatelist.PrivateList{}, pubItems, nil, counterID())
	var sawCipher, sawReal bool
	for _, f := range files {
		if f.BlobHash == "cipher" {
			sawCipher = true
		}
		if f.BlobHash == "realpub" {
			sawReal = true
		}
	}
	if sawCipher {
		t.Error("octet-stream blob must not migrate as a public node (privacy leak)")
	}
	if !sawReal {
		t.Error("a genuine public file should still migrate")
	}
}

// A file naming a folder path with no folder event gets synthesized ancestor
// folders, so it isn't orphaned.
func TestPlanMigrationSynthesizesImplicitFolders(t *testing.T) {
	priv := privatelist.PrivateList{Entries: []privatelist.PrivateEntry{
		{SHA256: "h", Name: "f.txt", FolderPath: "a/b/c"},
	}}
	folderPlans, files := planMigration(nil, priv, nil, nil, counterID())

	// a, a/b, a/b/c synthesized.
	if len(folderPlans) != 3 {
		t.Fatalf("want 3 synthesized folders, got %d: %+v", len(folderPlans), folderPlans)
	}
	byName := map[string]folderPlan{}
	for _, fp := range folderPlans {
		byName[fp.Node.Name] = fp
	}
	if byName["b"].Node.Parent != byName["a"].ID || byName["c"].Node.Parent != byName["b"].ID {
		t.Error("synthesized folder parents wrong")
	}
	if len(files) != 1 || files[0].Parent != byName["c"].ID {
		t.Errorf("file should land under the deepest synthesized folder: %+v", files)
	}
}

// A public sha that no folder lists lands at root; a private ciphertext blob that
// also appears in pubItems is not double-migrated as public.
func TestPlanMigrationRootAndPrivateExclusion(t *testing.T) {
	priv := privatelist.PrivateList{Entries: []privatelist.PrivateEntry{{SHA256: "hc", Name: "c"}}}
	pubItems := []library.Item{
		{SHA256: "hloose"}, // no folder -> root
		{SHA256: "hc"},     // also the private ciphertext -> must be skipped as public
	}
	folderPlans, files := planMigration(nil, priv, pubItems, nil, counterID())
	if len(folderPlans) != 0 {
		t.Errorf("no folders expected, got %+v", folderPlans)
	}
	var loose, cNode int
	for _, f := range files {
		if f.BlobHash == "hloose" {
			loose++
			if f.Parent != drive.Root {
				t.Errorf("loose public file should sit at root: %+v", f)
			}
		}
		if f.BlobHash == "hc" {
			cNode++
		}
	}
	if loose != 1 {
		t.Error("expected one loose public file")
	}
	// hc appears once (the private entry), never a second time as public.
	if cNode != 1 {
		t.Errorf("private ciphertext must not be double-migrated as public (got %d hc nodes)", cNode)
	}
}
