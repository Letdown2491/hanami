package dashboard

import (
	"sort"
	"strings"

	"hanami/internal/drive"
	"hanami/internal/folders"
	"hanami/internal/library"
	"hanami/internal/privatelist"
)

// folderPlan is a folder node to create during migration, with its assigned id so
// children can reference it as their parent.
type folderPlan struct {
	ID   string
	Node drive.Node
}

// planMigration computes the drive nodes to create from the legacy library model
// (the Model-2 one-way migration). Folders come back parent-first, each with its
// assigned id, so the caller publishes them in order and children can reference
// parent ids; file nodes follow, parent set to the resolved folder id (or Root).
// Pure and deterministic given newID. Implicit folder paths, named by a file but
// lacking a folder event, are synthesized so no file is orphaned. The file's own
// folder is the source of truth (private entries carry FolderPath; a public file's
// folder comes from the legacy folder that lists its sha).
func planMigration(folderList []folders.Folder, priv privatelist.PrivateList, pubItems []library.Item, names map[string]string, newID func() string) ([]folderPlan, []drive.Node) {
	// Explicit-folder metadata (share policy) keyed by path.
	meta := map[string]folders.Folder{}
	for _, f := range folderList {
		if f.Path != "" {
			meta[f.Path] = f
		}
	}

	// Private shas, so public folder-membership excludes private ciphertext blobs.
	privShas := map[string]bool{}
	for _, e := range priv.Entries {
		privShas[e.SHA256] = true
	}
	// Public file -> its folder path (from legacy folder membership).
	shaFolder := map[string]string{}
	for _, f := range folderList {
		for _, sha := range f.SHAs {
			if !privShas[sha] {
				shaFolder[sha] = f.Path
			}
		}
	}

	// Every folder path we need: explicit folders + every ancestor of a file's path.
	need := map[string]bool{}
	addAncestors := func(p string) {
		for p = strings.Trim(p, "/"); p != ""; {
			need[p] = true
			if i := strings.LastIndex(p, "/"); i >= 0 {
				p = p[:i]
			} else {
				p = ""
			}
		}
	}
	for _, f := range folderList {
		addAncestors(f.Path)
	}
	for _, e := range priv.Entries {
		addAncestors(e.FolderPath)
	}
	for _, it := range pubItems {
		addAncestors(shaFolder[it.SHA256])
	}

	// Shallow-first so a parent gets its id before its children resolve it.
	paths := make([]string, 0, len(need))
	for p := range need {
		paths = append(paths, p)
	}
	sort.Slice(paths, func(i, j int) bool {
		if di, dj := strings.Count(paths[i], "/"), strings.Count(paths[j], "/"); di != dj {
			return di < dj
		}
		return paths[i] < paths[j]
	})

	pathID := map[string]string{}
	var fps []folderPlan
	for _, p := range paths {
		id := newID()
		pathID[p] = id
		parent := drive.Root
		name := p
		if i := strings.LastIndex(p, "/"); i >= 0 {
			parent = pathID[p[:i]] // parent already assigned (shallower)
			name = p[i+1:]
		}
		node := drive.Node{Type: drive.TypeFolder, Name: name, Parent: parent}
		if m, ok := meta[p]; ok {
			node.SharePolicy = m.SharePolicy
		}
		fps = append(fps, folderPlan{ID: id, Node: node})
	}

	parentOf := func(path string) string {
		if path = strings.Trim(path, "/"); path != "" {
			if id, ok := pathID[path]; ok {
				return id
			}
		}
		return drive.Root
	}

	var files []drive.Node
	for _, e := range priv.Entries {
		var size int64
		if e.Size != nil {
			size = *e.Size
		}
		n := drive.Node{
			Type: drive.TypeFile, Name: e.Name, Parent: parentOf(e.FolderPath),
			BlobHash: e.SHA256, Size: size, MIME: e.Type, Public: false,
		}
		if e.Encryption != nil {
			n.BlobKey, n.BlobNonce = e.Encryption.Key, e.Encryption.IV
		}
		files = append(files, n)
	}
	for _, it := range pubItems {
		if privShas[it.SHA256] {
			continue // a private ciphertext blob, already handled above
		}
		files = append(files, drive.Node{
			Type: drive.TypeFile, Name: names[it.SHA256], Parent: parentOf(shaFolder[it.SHA256]),
			BlobHash: it.SHA256, Size: it.Size, MIME: it.Type, Public: true,
		})
	}
	return fps, files
}
