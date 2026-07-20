package dashboard

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"hanami/internal/appdata"
	"hanami/internal/drive"
	"hanami/internal/session"

	"github.com/nbd-wtf/go-nostr"
)

// loadDriveKey returns the session user's drive key, unlocking it once and caching
// it for the session (keyed by pubkey, guarded by d.mu). It returns ok=false when
// no drive key exists yet, or when the session can't decrypt (no signer). One
// signer decrypt per session; later calls hit the cache and never touch the signer.
func (d *Dashboard) loadDriveKey(ctx context.Context, sess *session.Session) ([drive.KeyLen]byte, bool) {
	var zero [drive.KeyLen]byte
	if sess == nil {
		return zero, false
	}
	d.mu.Lock()
	if k, ok := d.driveKeys[sess.Pubkey]; ok {
		d.mu.Unlock()
		return k, true
	}
	d.mu.Unlock()

	_, dec := d.appdataCrypto(ctx, sess)
	if dec == nil {
		return zero, false // read-only session: can't unlock
	}
	evs := d.fetchAppData(ctx, sess.Relays, sess.Pubkey, appdata.NSDriveKey)
	ev, ok := evs[appdata.NSDriveKey]
	if !ok {
		return zero, false // no drive yet
	}
	var doc drive.KeyDoc
	if err := appdata.Parse(ev, dec, &doc); err != nil {
		return zero, false
	}
	k, err := doc.Decode()
	if err != nil {
		return zero, false
	}
	d.mu.Lock()
	d.driveKeys[sess.Pubkey] = k
	d.mu.Unlock()
	return k, true
}

// ensureDriveKey returns the session user's drive key, creating and publishing one
// on first use. It requires a signer (to encrypt + publish); a read-only session or
// a publish failure returns an error.
func (d *Dashboard) ensureDriveKey(ctx context.Context, sess *session.Session) ([drive.KeyLen]byte, error) {
	// Serialize create-on-first-use: without this, two concurrent writers could both
	// miss the key and each publish a different one (last-writer-wins on the
	// replaceable event), permanently orphaning nodes encrypted under the loser. The
	// lock is held only around the rare first-use creation; loadDriveKey hits the
	// in-memory cache on the common path.
	d.driveKeyGen.Lock()
	defer d.driveKeyGen.Unlock()
	if k, ok := d.loadDriveKey(ctx, sess); ok {
		return k, nil
	}
	var zero [drive.KeyLen]byte
	enc, _ := d.appdataCrypto(ctx, sess)
	if enc == nil {
		return zero, errors.New("sign in with a signer to create your drive")
	}
	k, err := drive.NewKey()
	if err != nil {
		return zero, err
	}
	ev, err := appdata.Event(appdata.NSDriveKey, enc, drive.Wrap(k))
	if err != nil {
		return zero, err
	}
	if err := d.publish(ctx, sess, ev); err != nil {
		return zero, err
	}
	d.mu.Lock()
	d.driveKeys[sess.Pubkey] = k
	d.mu.Unlock()
	return k, nil
}

// forgetDriveKey drops a cached drive key (on logout), so the unlocked key does not
// linger in memory after the session ends.
func (d *Dashboard) forgetDriveKey(pubkey string) {
	d.mu.Lock()
	delete(d.driveKeys, pubkey)
	d.mu.Unlock()
}

// fetchDriveNodes loads all of the user's drive-node events (kind:30630) from
// relays. Each node is a parameterized-replaceable event, so FetchManyReplaceable
// already returns the newest per node id. Guarded for nil pool / no relays; bounded
// by a read timeout so a stalled relay can't hang the assembly (the NIP-65 lesson).
func (d *Dashboard) fetchDriveNodes(ctx context.Context, relays []string, pubkey string) []*nostr.Event {
	if d.pool == nil || len(relays) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var out []*nostr.Event
	d.pool.FetchManyReplaceable(ctx, relays, nostr.Filter{
		Kinds:   []int{drive.NodeKind},
		Authors: []string{pubkey},
	}).Range(func(_ nostr.ReplaceableKey, ev *nostr.Event) bool {
		if ev != nil {
			out = append(out, ev)
		}
		return true
	})
	return out
}

// driveNodeBySha returns a file node (id + node) by its blob hash, so a handler
// can modify and republish it (rename/move). ok=false if no file node holds it.
func driveNodeBySha(tree *drive.Tree, sha string) (string, drive.Node, bool) {
	for id, n := range tree.Nodes() {
		if n.Type == drive.TypeFile && n.BlobHash == sha {
			return id, n, true
		}
	}
	return "", drive.Node{}, false
}

// driveFileNodeID resolves a file's drive node id from its blob hash (drive
// nodes are keyed by opaque id, but the UI/handlers address files by sha). Returns
// false if the drive isn't active or no file node holds that hash.
func (d *Dashboard) driveFileNodeID(ctx context.Context, sess *session.Session, sha string) (string, bool) {
	tree, ok := d.loadDriveTree(ctx, sess)
	if !ok {
		return "", false
	}
	for id, n := range tree.Nodes() {
		if n.Type == drive.TypeFile && n.BlobHash == sha {
			return id, true
		}
	}
	return "", false
}

// driveFolderIDByPath resolves a folder's drive node id from its derived path
// (URLs/handlers still address folders by path in the drive era). Returns Root for
// the empty path or a path that resolves to no folder.
func driveFolderIDByPath(tree *drive.Tree, path string) string {
	id, _ := driveFolderByPath(tree, path)
	return id
}

// driveFolderByPath resolves a folder path to its node id and whether it resolved.
// found=false for a non-empty path that matches no folder, so callers can error
// instead of silently dumping to root (e.g. a move whose target vanished, or a
// partial node fetch). The empty path is the root (found=true).
func driveFolderByPath(tree *drive.Tree, path string) (string, bool) {
	path = strings.Trim(path, "/")
	if path == "" {
		return drive.Root, true
	}
	for id, n := range tree.Nodes() {
		if n.Type == drive.TypeFolder && tree.Path(id) == path {
			return id, true
		}
	}
	return drive.Root, false
}

// driveFolderSubtree returns a folder node id plus all its descendant folder ids
// (depth-first). Used to delete a folder and its subfolders; file children are left
// alone (they become orphans -> root, matching "your files are not deleted").
func driveFolderSubtree(tree *drive.Tree, rootID string) []string {
	var out []string
	seen := map[string]bool{} // guard against a corrupt parent cycle (mirrors Tree.Path)
	var walk func(id string)
	walk = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		out = append(out, id)
		for _, c := range tree.ChildFolders(id) {
			walk(c.ID)
		}
	}
	walk(rootID)
	return out
}

// deleteDriveNodesForShas deletes the drive file nodes for a set of blob hashes in
// one tree load (for bulk operations). No-op when the drive isn't active.
func (d *Dashboard) deleteDriveNodesForShas(ctx context.Context, sess *session.Session, shas []string) {
	if !d.hasDrive(ctx, sess) {
		return
	}
	tree, ok := d.loadDriveTree(ctx, sess)
	if !ok {
		return
	}
	byHash := map[string]string{}
	for id, n := range tree.Nodes() {
		if n.Type == drive.TypeFile && n.BlobHash != "" {
			byHash[n.BlobHash] = id
		}
	}
	for _, sha := range shas {
		if id, ok := byHash[sha]; ok {
			_ = d.deleteNode(ctx, sess, id)
		}
	}
}

// pendingNode is a recent local drive write kept in an in-memory overlay, so it
// shows in the view immediately (before relays index it) and survives propagation
// lag. Aged out after pendingTTL, by which point the relay fetch reflects it.
type pendingNode struct {
	node drive.Node
	at   time.Time
}

const pendingTTL = 2 * time.Minute

// stashPending records a just-published node in the session overlay.
func (d *Dashboard) stashPending(pubkey, id string, n drive.Node) {
	d.mu.Lock()
	if d.pendingNodes[pubkey] == nil {
		d.pendingNodes[pubkey] = map[string]pendingNode{}
	}
	d.pendingNodes[pubkey][id] = pendingNode{node: n, at: time.Now()}
	d.mu.Unlock()
}

// pendingFor returns the session's non-expired pending writes, pruning stale ones.
func (d *Dashboard) pendingFor(pubkey string) map[string]drive.Node {
	out := map[string]drive.Node{}
	d.mu.Lock()
	m := d.pendingNodes[pubkey]
	for id, p := range m {
		if time.Since(p.at) > pendingTTL {
			delete(m, id) // relays have caught up; drop the overlay entry
			continue
		}
		out[id] = p.node
	}
	d.mu.Unlock()
	return out
}

// putNode publishes (creates or replaces) a drive node under the session's drive
// key, ensuring the drive key exists first, and stashes it in the pending overlay
// so it shows instantly. Shared by the write path and the migration. d.publish
// invalidates the view cache, so the change shows on the next render.
func (d *Dashboard) putNode(ctx context.Context, sess *session.Session, id string, n drive.Node) error {
	dk, err := d.ensureDriveKey(ctx, sess)
	if err != nil {
		return err
	}
	ev, err := drive.NodeEvent(id, n, dk)
	if err != nil {
		return err
	}
	if err := d.publishRetry(ctx, sess, ev); err != nil {
		return err
	}
	d.stashPending(sess.Pubkey, id, n)
	return nil
}

// publishRetry publishes with a few backoff retries, so a transient signer/relay
// failure (notably a browser (NIP-07) signer timing out mid-bulk-import) doesn't
// abort the whole operation. Each attempt re-signs a fresh event; safe for the
// replaceable 30630 nodes and NIP-09 deletes. Aborts immediately if the context is
// cancelled.
func (d *Dashboard) publishRetry(ctx context.Context, sess *session.Session, ev nostr.Event) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
		if err = d.publish(ctx, sess, ev); err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return err
		}
	}
	return err
}

// createNode generates a fresh node id, publishes the node, and returns the id.
func (d *Dashboard) createNode(ctx context.Context, sess *session.Session, n drive.Node) (string, error) {
	id, err := drive.NewID()
	if err != nil {
		return "", err
	}
	return id, d.putNode(ctx, sess, id, n)
}

// deleteNode publishes a NIP-09 (kind:5) deletion for a drive node.
func (d *Dashboard) deleteNode(ctx context.Context, sess *session.Session, id string) error {
	if sess == nil || sess.Signer == nil {
		return errors.New("sign in with a signer to delete")
	}
	// Tombstone: replace the node with a deleted marker. Because 30630 is
	// parameterized-replaceable, relays keep this newest version, so the deletion
	// survives even where NIP-09 isn't honored and across restarts. putNode also
	// stashes it in the pending overlay, so it disappears from the view instantly.
	if err := d.putNode(ctx, sess, id, drive.Node{Deleted: true}); err != nil {
		return err
	}
	// Also NIP-09, best-effort, to free storage on relays that honor it.
	_ = d.publishRetry(ctx, sess, nostr.Event{
		Kind: 5,
		Tags: nostr.Tags{{"a", fmt.Sprintf("%d:%s:%s", drive.NodeKind, sess.Pubkey, id)}},
	})
	return nil
}

// hasDrive reports whether mutations should write drive nodes: the gate is on AND
// a drive key exists. It matches driveActive's condition (a drive exists iff its
// key does) but is lighter, no full node fetch, so mutation handlers can cheaply
// choose the drive vs legacy write path and stay consistent with the rendered view.
func (d *Dashboard) hasDrive(ctx context.Context, sess *session.Session) bool {
	if !d.cfg.DriveEnabled {
		return false
	}
	_, ok := d.loadDriveKey(ctx, sess)
	return ok
}

// driveActive reports whether the drive-defined view should be used: the config
// gate (drive_enabled) must be on AND a drive must exist for this session. The gate
// keeps the incomplete drive path unreachable on a stable instance, so migrating
// or an accidental drive event can't switch the view into the half-built state.
func (d *Dashboard) driveActive(ctx context.Context, sess *session.Session) (*drive.Tree, bool) {
	if !d.cfg.DriveEnabled {
		return nil, false
	}
	// Never flip the view to the drive while a migration is running: the drive key
	// is minted at the first published node, so the tree is partial mid-migration,
	// and a partial view would render not-yet-migrated private ciphertext into the
	// (public) Unindexed grid. Stay on the legacy view until the import completes.
	if d.migrateSnapshot(sess.Pubkey).Running {
		return nil, false
	}
	return d.loadDriveTree(ctx, sess)
}

// loadDriveTree fetches the user's drive nodes, decrypts them under the session's
// drive key, and assembles the tree. Returns ok=false when there is no drive key
// yet (no drive) or the session can't decrypt. A node that fails to decrypt or
// parse is skipped, so a foreign or corrupt event never breaks the view.
func (d *Dashboard) loadDriveTree(ctx context.Context, sess *session.Session) (*drive.Tree, bool) {
	dk, ok := d.loadDriveKey(ctx, sess)
	if !ok {
		return nil, false
	}
	nodes := map[string]drive.Node{}
	for _, ev := range d.fetchDriveNodes(ctx, sess.Relays, sess.Pubkey) {
		id, n, err := drive.ParseNode(ev, dk)
		if err != nil || id == "" {
			continue
		}
		nodes[id] = n
	}
	// Overlay recent local writes (create/edit/tombstone), so a just-made change
	// shows before relays index it; a pending write wins over the relay version.
	for id, n := range d.pendingFor(sess.Pubkey) {
		nodes[id] = n
	}
	// Drop tombstoned nodes (deleted, from a pending tombstone or a propagated one).
	for id, n := range nodes {
		if n.Deleted {
			delete(nodes, id)
		}
	}
	return drive.BuildTree(nodes), true
}
