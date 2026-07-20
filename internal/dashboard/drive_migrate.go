package dashboard

import (
	"context"
	"errors"
	"sort"
	"strings"

	"hanami/internal/drive"
	"hanami/internal/folders"
	"hanami/internal/library"
	"hanami/internal/privatelist"
	"hanami/internal/session"
)

// errLockedList blocks the import when the legacy private list is a
// passphrase-locked envelope that hasn't been unlocked: reading it would silently
// omit every private file, so we refuse rather than migrate a partial library.
var errLockedList = errors.New("Unlock your private list first, then import (otherwise your private files would be left behind).")

// folderPlan is a folder node to create during migration, with its assigned id so
// children can reference it as their parent, and its derived path for idempotent
// dedup against an already-partly-migrated drive.
type folderPlan struct {
	ID   string
	Path string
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
func planMigration(folderList []folders.Folder, priv privatelist.PrivateList, pubItems []library.Item, pubMeta map[string]privatelist.FileMeta, newID func() string) ([]folderPlan, []drive.Node) {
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
		fps = append(fps, folderPlan{ID: id, Path: p, Node: node})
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
			Servers:  e.Servers, // preserve placement so a private blob stays findable
			PlainSHA: e.PlainSHA, Dim: e.Dim, Alt: e.Alt,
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
		// Never migrate an octet-stream /list blob as public: that's exactly how a
		// private ciphertext is stored, and if its private-list entry failed to load
		// (a transient relay miss, not a lock) migrating it as public would leak it
		// permanently. Skipping it leaves it Unindexed, recoverable on a re-run once
		// the private list loads. Genuinely-binary public files land in Unindexed too
		// (rare; the user can re-file them).
		if it.Type == "application/octet-stream" {
			continue
		}
		m := pubMeta[it.SHA256]
		files = append(files, drive.Node{
			Type: drive.TypeFile, Name: m.Name, Parent: parentOf(shaFolder[it.SHA256]),
			BlobHash: it.SHA256, Size: it.Size, MIME: it.Type, Public: true,
			Servers: it.Servers, UploadedAt: it.Uploaded,
			Dim: m.Dim, Alt: m.Alt,
		})
	}
	return fps, files
}

// legacyModel reads the pre-drive library directly (folders, private list, /list
// items, and a sha->name map), bypassing cachedView, which, once a drive exists,
// returns the drive model rather than legacy. The migration is the sole legacy
// reader, so it must read the legacy events itself.
func (d *Dashboard) legacyModel(ctx context.Context, sess *session.Session) ([]folders.Folder, privatelist.PrivateList, []library.Item, map[string]privatelist.FileMeta) {
	var decrypt privatelist.DecryptFunc
	if sess.Signer != nil {
		sgn := sess.Signer
		decrypt = func(peer, ct string) (string, error) { return sgn.NIP44Decrypt(ctx, peer, ct) }
	}
	fs, pl := d.hydrate(ctx, sess.Relays, sess.Pubkey, decrypt, sess.PassKey)
	lib := library.Load(ctx, d.store, d.libraryServers(sess), sess.Pubkey, sess.Signer)
	// Public metadata for the migration: kind:30065 events (name/dim/alt), overlaid
	// with folder name hints where a file has no meta name.
	pubMeta := map[string]privatelist.FileMeta{}
	for sha, meta := range d.fetchPublicMeta(ctx, sess.Relays, sess.Pubkey) {
		pubMeta[sha] = meta
	}
	for sha, name := range folders.BuildNameMap(fs) {
		if m := pubMeta[sha]; m.Name == "" {
			m.SHA256, m.Name = sha, name
			pubMeta[sha] = m
		}
	}
	return fs, pl, lib.Items, pubMeta
}

// drivePending counts the drive nodes the migration would still publish: legacy
// folders not yet in the drive plus files not yet in it (by blob hash). The modal
// uses it to show whether there's anything to import (a dry run of migrateToDrive).
func (d *Dashboard) drivePending(ctx context.Context, sess *session.Session) (int, string) {
	if !d.cfg.DriveEnabled {
		return 0, ""
	}
	fs, pl, pubItems, pubMeta := d.legacyModel(ctx, sess)
	if pl.Locked {
		return 0, errLockedList.Error() // block: private files would be silently dropped
	}
	existingByPath := map[string]bool{}
	existingHashes := map[string]bool{}
	if tree, ok := d.loadDriveTree(ctx, sess); ok {
		for id, n := range tree.Nodes() {
			if n.Type == drive.TypeFolder {
				existingByPath[tree.Path(id)] = true
			}
		}
		existingHashes = tree.FileHashes()
	}
	folderPlans, fileNodes := planMigration(fs, pl, pubItems, pubMeta, func() string {
		id, _ := drive.NewID()
		return id
	})
	n := 0
	for _, fp := range folderPlans {
		if !existingByPath[fp.Path] {
			n++
		}
	}
	for _, fn := range fileNodes {
		if !existingHashes[fn.BlobHash] {
			n++
		}
	}
	return n, ""
}

// migrateToDrive imports the legacy library into the encrypted drive (Model 2,
// one-way). Idempotent + resumable: an existing drive folder (by path) is reused
// and a file already present (by blob hash) is skipped, so a re-run after an
// interruption only publishes what's missing. It does NOT delete legacy events,
// that stays a separate, verified cleanup step, so an interrupted migration never
// loses data. Returns the number of nodes published.
func (d *Dashboard) migrateToDrive(ctx context.Context, sess *session.Session) (int, error) {
	fs, pl, pubItems, pubMeta := d.legacyModel(ctx, sess)
	if pl.Locked {
		// Never import a locked list: its private files (and their keys) would be
		// dropped, and their ciphertext blobs would be miscategorized as public.
		return 0, errLockedList
	}

	// Current drive state, for idempotency.
	existingByPath := map[string]string{} // folder path -> existing node id
	existingHashes := map[string]bool{}   // file blob hashes already in the drive
	if tree, ok := d.loadDriveTree(ctx, sess); ok {
		for id, n := range tree.Nodes() {
			if n.Type == drive.TypeFolder {
				existingByPath[tree.Path(id)] = id
			}
		}
		existingHashes = tree.FileHashes()
	}

	folderPlans, fileNodes := planMigration(fs, pl, pubItems, pubMeta, func() string {
		id, _ := drive.NewID()
		return id
	})

	// Count what actually needs publishing (not already migrated), for the progress
	// bar the modal shows while running.
	total := 0
	for _, fp := range folderPlans {
		if _, ok := existingByPath[fp.Path]; !ok {
			total++
		}
	}
	for _, fn := range fileNodes {
		if !existingHashes[fn.BlobHash] {
			total++
		}
	}
	d.bumpMigrate(sess.Pubkey, 0, total)

	published := 0
	remap := map[string]string{} // plan id -> actual id (existing or newly published)
	for _, fp := range folderPlans {
		node := fp.Node
		if r, ok := remap[node.Parent]; ok {
			node.Parent = r
		}
		if existing, ok := existingByPath[fp.Path]; ok {
			remap[fp.ID] = existing // already migrated: reuse its id for children
			continue
		}
		if err := d.putNode(ctx, sess, fp.ID, node); err != nil {
			return published, err
		}
		remap[fp.ID] = fp.ID
		existingByPath[fp.Path] = fp.ID
		published++
		d.bumpMigrate(sess.Pubkey, published, total)
	}
	for _, fn := range fileNodes {
		if existingHashes[fn.BlobHash] {
			continue // already migrated
		}
		if r, ok := remap[fn.Parent]; ok {
			fn.Parent = r
		}
		if _, err := d.createNode(ctx, sess, fn); err != nil {
			return published, err
		}
		published++
		d.bumpMigrate(sess.Pubkey, published, total)
	}
	return published, nil
}
