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
//
//lint:ignore ST1005 user-facing message shown in the migration modal
var errLockedList = errors.New("Some of your private files couldn't be read (unlock your private list, or reconnect your signer if it dropped), so import is paused, otherwise those files would be left behind. Fix that and try importing again.")

// errListUnavailable blocks the import when none of your Blossom servers could be
// listed (typically the signer wasn't connected to sign the /list request), so the
// public file set is untrustworthy. Reconnect your signer and retry.
//
//lint:ignore ST1005 user-facing message shown in the migration modal
var errListUnavailable = errors.New("Couldn't list your Blossom servers (is your signer connected?). Reconnect and try importing again, so no public files are missed.")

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
	// Every public file to migrate: the UNION of /list blobs (pubItems) and public
	// folder members (shaFolder). A foldered public file that /list didn't return, e.g.
	// the signed /list failed mid-migration ("browser signer not connected"), still
	// migrates from its folder membership, so a /list hiccup can't strand a foldered
	// file and leave its folder empty.
	byList := map[string]*library.Item{}
	for i := range pubItems {
		byList[pubItems[i].SHA256] = &pubItems[i]
	}
	pubShas := map[string]bool{}
	for i := range pubItems {
		if !privShas[pubItems[i].SHA256] {
			pubShas[pubItems[i].SHA256] = true
		}
	}
	for sha := range shaFolder { // shaFolder already excludes private shas
		pubShas[sha] = true
	}
	shas := make([]string, 0, len(pubShas))
	for sha := range pubShas {
		shas = append(shas, sha)
	}
	sort.Strings(shas) // deterministic node order
	for _, sha := range shas {
		m := pubMeta[sha]
		// Type/size/servers/time: prefer the /list descriptor when we have it, else the
		// folder-derived metadata, so a file absent from /list still gets a name.
		mime, size, servers, uploaded := m.Type, int64(0), m.Servers, int64(0)
		if m.Size != nil {
			size = *m.Size
		}
		if it := byList[sha]; it != nil {
			if it.Type != "" {
				mime = it.Type
			}
			if it.Size != 0 {
				size = it.Size
			}
			if len(it.Servers) != 0 {
				servers = it.Servers
			}
			uploaded = it.Uploaded
		}
		// Never migrate an octet-stream blob as public: that's exactly how a private
		// ciphertext is stored, and if its private-list entry failed to load (a transient
		// miss, not a lock) migrating it as public would leak it permanently. Skipping it
		// leaves it Unindexed, recoverable on a re-run. Genuinely-binary public files land
		// in Unindexed too (rare; the user can re-file them).
		if mime == "application/octet-stream" {
			continue
		}
		files = append(files, drive.Node{
			Type: drive.TypeFile, Name: m.Name, Parent: parentOf(shaFolder[sha]),
			BlobHash: sha, Size: size, MIME: mime, Public: true,
			Servers: servers, UploadedAt: uploaded, Dim: m.Dim, Alt: m.Alt,
		})
	}
	return fps, files
}

// legacyModel reads the pre-drive library directly (folders, private list, /list
// items, and a sha->name map), bypassing cachedView, which, once a drive exists,
// returns the drive model rather than legacy. The migration is the sole legacy
// reader, so it must read the legacy events itself.
func (d *Dashboard) legacyModel(ctx context.Context, sess *session.Session) ([]folders.Folder, privatelist.PrivateList, []library.Item, map[string]privatelist.FileMeta, bool) {
	var decrypt privatelist.DecryptFunc
	if sess.Signer != nil {
		sgn := sess.Signer
		decrypt = func(peer, ct string) (string, error) { return sgn.NIP44Decrypt(ctx, peer, ct) }
	}
	fs, pl := d.hydrate(ctx, sess.Relays, sess.Pubkey, decrypt, sess.PassKey)
	lib := library.Load(ctx, d.store, d.libraryServers(sess), sess.Pubkey, sess.Signer)
	// listOK is false when every declared Blossom server failed to list (e.g. the
	// signed /list couldn't be signed, "browser signer not connected"). Folder-membered
	// public files still migrate from folder events, but an all-servers failure means
	// the public /list is untrustworthy, so the migration should not run on it
	// (unfoldered public files would be missed).
	listOK := true
	remote, ok := 0, 0
	for _, s := range lib.Servers {
		remote++
		if s.OK {
			ok++
		}
	}
	if remote > 0 && ok == 0 {
		listOK = false
	}
	// Public metadata for the migration. A Bloom user's public file names live on
	// their folder events (there were never per-file public metadata events), so the
	// name map is built straight from the folder hints.
	pubMeta := map[string]privatelist.FileMeta{}
	for sha, name := range folders.BuildNameMap(fs) {
		m := pubMeta[sha]
		m.SHA256, m.Name = sha, name
		pubMeta[sha] = m
	}
	return fs, pl, lib.Items, pubMeta, listOK
}

// drivePending counts the drive nodes the migration would still publish: legacy
// folders not yet in the drive plus files not yet in it (by blob hash). The modal
// uses it to show whether there's anything to import (a dry run of migrateToDrive).
// migrateVisible reports whether the Bloom Migration row should surface for this
// session. It shows for a writer who is either not yet on the drive (an un-migrated
// operator with legacy data to import, or a fresh operator in the brief window before
// auto-init) or already has drive content (so Reset / re-import stays reachable). A
// fresh operator on an empty, auto-initialized drive sees nothing: there is nothing to
// import and nothing to reset.
func (d *Dashboard) migrateVisible(ctx context.Context, sess *session.Session) bool {
	if sess == nil || !sess.CanUpload() {
		return false
	}
	if !d.hasDrive(ctx, sess) {
		return true // no drive yet → offer the import
	}
	// Don't block the settings render decrypting/fetching the drive tree just to count
	// nodes (that's a bunker round-trip on a cold session). Only inspect the tree when the
	// drive key is already unlocked this session; otherwise assume a populated drive and
	// hide the import pane until the drive is warm.
	if !d.driveKeyCached(sess.Pubkey) {
		return false
	}
	tree, ok := d.loadDriveTree(ctx, sess)
	return ok && len(tree.Nodes()) > 0
}

func (d *Dashboard) drivePending(ctx context.Context, sess *session.Session) (int, string) {
	fs, pl, pubItems, pubMeta, listOK := d.legacyModel(ctx, sess)
	if pl.Locked {
		return 0, errLockedList.Error() // block: private files would be silently dropped
	}
	if !listOK {
		// /list failed on every server, so unfoldered public files are absent from the
		// plan; pending could read 0 and mark the migration "complete" though those files
		// were never imported. Block until a listing succeeds.
		return 0, errListUnavailable.Error()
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
	fs, pl, pubItems, pubMeta, listOK := d.legacyModel(ctx, sess)
	if !listOK {
		// The public /list failed on every server: don't import against a partial view
		// (unfoldered public files would be missed). Foldered files would still come in,
		// but a clean retry once the signer is connected is safer.
		return 0, errListUnavailable
	}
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
