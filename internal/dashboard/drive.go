package dashboard

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"hanami/internal/appdata"
	"hanami/internal/drive"
	"hanami/internal/eventvault"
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
	evs := d.fetchAppDataVaulted(ctx, sess, appdata.NSDriveKey)
	ev, ok := evs[appdata.NSDriveKey]
	if !ok {
		// Nothing on relays or in the local vault. On a fresh disk that's just an empty
		// vault, not a keyless user, so try a peer restore, then re-read. shouldRestore
		// single-flights and only latches on a definitive outcome, so a transient peer
		// outage retries on the next load rather than declaring the user keyless.
		if d.shouldRestore(sess.Pubkey) {
			restored, definitive := d.restoreFromPeers(ctx, sess.Pubkey)
			d.finishRestore(sess.Pubkey, definitive)
			if restored {
				evs = d.fetchAppDataVaulted(ctx, sess, appdata.NSDriveKey)
				ev, ok = evs[appdata.NSDriveKey]
			}
		}
		if !ok {
			return zero, false // no drive found (yet)
		}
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
	// Don't mint a fresh drive key while a drive might still exist on a backup peer we
	// couldn't reach: a divergent key would orphan every existing private file under the
	// unrecovered one. Refuse until a restore has definitively confirmed no drive exists.
	if d.hasBackupPeers() && !d.restoreConfirmed(sess.Pubkey) {
		return zero, errors.New("couldn't reach your backup peers to check for an existing drive; check peer connectivity and try again")
	}
	// Same hazard for relays: a "no drive key" read is ambiguous between "this npub
	// genuinely has no drive" and "the read didn't reach a relay that holds it". Minting
	// on the latter forks the key and orphans every existing file. So probe the relays
	// with EOSE awareness and only mint when a relay AUTHORITATIVELY confirmed no key
	// (reached end-of-stored without it); a mere socket connection isn't enough, and an
	// inconclusive read refuses to mint so a transient outage on a fresh disk can't fork.
	probeEv, authoritative := d.driveKeyProbe(ctx, sess.Relays, sess.Pubkey)
	if !authoritative {
		return zero, errors.New("couldn't confirm with your relays whether a drive already exists; check your connection and try again")
	}
	enc, dec := d.appdataCrypto(ctx, sess)
	if enc == nil {
		return zero, errors.New("sign in with a signer to create your drive")
	}
	if probeEv != nil {
		// A relay had the key after all (the earlier read raced past it): adopt it instead
		// of minting a divergent one, capturing it durably on the way. If it can't be
		// unlocked right now, error rather than fork.
		if dec != nil {
			var doc drive.KeyDoc
			if err := appdata.Parse(probeEv, dec, &doc); err == nil {
				if k, err := doc.Decode(); err == nil {
					if d.vault != nil && acceptableVaultEvent(probeEv) {
						_ = d.vault.Put(probeEv, eventvault.Local)
					}
					d.mu.Lock()
					d.driveKeys[sess.Pubkey] = k
					d.mu.Unlock()
					return k, nil
				}
			}
		}
		return zero, errors.New("found an existing drive but couldn't unlock it right now; try again")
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

// driveKeyProbeTimeout bounds the authoritative drive-key read the mint decision makes;
// driveKeyProbeGrace is how long it keeps draining events after EOSE, so a stored key
// event that races just behind the EOSE signal can't be missed (which would fork the key).
const (
	driveKeyProbeTimeout = 8 * time.Second
	driveKeyProbeGrace   = 500 * time.Millisecond
)

// driveKeyProbe does an EOSE-aware read of the user's drive-key event across their relays.
// It returns the newest key event any relay served, and authoritative=true only if EVERY
// subscription reached EOSE (end of stored events) within the window, so "no event" is a
// genuine absence rather than a slow or unreachable relay. ensureDriveKey uses this so a
// mere socket connection (the old relaysReachable check) can't be mistaken for "no drive
// exists" and mint a divergent key. A read that never EOSEs is inconclusive (false), which
// fail-safely refuses to mint: a blocked first-time create is retriable; a forked key is
// not. Nil pool / no relays is inconclusive too.
func (d *Dashboard) driveKeyProbe(ctx context.Context, relays []string, pubkey string) (ev *nostr.Event, authoritative bool) {
	if d.pool == nil || len(relays) == 0 {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, driveKeyProbeTimeout)
	defer cancel()
	filter := nostr.Filter{
		Kinds:   []int{appdata.Kind},
		Authors: []string{pubkey},
		Tags:    nostr.TagMap{"d": []string{appdata.NSDriveKey}},
	}
	take := func(re nostr.RelayEvent) {
		if re.Event != nil && (ev == nil || re.Event.CreatedAt > ev.CreatedAt) {
			ev = re.Event
		}
	}
	eose := make(chan struct{})
	events := d.pool.SubscribeManyNotifyEOSE(ctx, relays, filter, eose)
	for {
		select {
		case re, ok := <-events:
			if !ok {
				return ev, authoritative // channel closed (ctx ended) before EOSE: inconclusive
			}
			take(re)
		case <-eose:
			// All relays reached end-of-stored: presence/absence is now authoritative. Drain
			// any event delivered just before EOSE was observed (cross-channel select race)
			// so the key can't be missed, then conclude.
			grace, gcancel := context.WithTimeout(ctx, driveKeyProbeGrace)
			for {
				select {
				case re, ok := <-events:
					if !ok {
						gcancel()
						return ev, true
					}
					take(re)
				case <-grace.Done():
					gcancel()
					return ev, true
				}
			}
		case <-ctx.Done():
			return ev, authoritative
		}
	}
}

// forgetDriveKey drops a cached drive key (on logout), so the unlocked key does not
// linger in memory after the session ends. It also clears the two caches that hold
// decrypted node content, the pending overlay and the fetched-node cache, since both
// keep plaintext per-file AES keys that must not outlast the session either.
func (d *Dashboard) forgetDriveKey(pubkey string) {
	d.mu.Lock()
	delete(d.driveKeys, pubkey)
	delete(d.pendingNodes, pubkey)
	delete(d.driveNodes, pubkey)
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
// lag. It records createdAt (the published event's timestamp) so loadDriveTree can
// tell when the relay has caught up and drop it (confirmation), and only overlay it
// while it is newer than the relay's version. The wall-clock at is a TTL backstop for
// a write that never comes back (e.g. it landed on a relay outside the read set).
type pendingNode struct {
	node      drive.Node
	createdAt nostr.Timestamp
	at        time.Time
}

// pendingTTL is a backstop only: the primary eviction is confirmation by the relay
// fetch (see loadDriveTree). It is long so a slow-to-index relay can't make a
// just-created node flicker (vanish at the TTL, reappear once the relay catches up).
const pendingTTL = 10 * time.Minute

// stashPending records a just-published node in the session overlay, tagged with the
// event's created_at so it can be confirmed and dropped once the relay returns it.
func (d *Dashboard) stashPending(pubkey, id string, n drive.Node, createdAt nostr.Timestamp) {
	d.mu.Lock()
	if d.pendingNodes[pubkey] == nil {
		d.pendingNodes[pubkey] = map[string]pendingNode{}
	}
	d.pendingNodes[pubkey][id] = pendingNode{node: n, createdAt: createdAt, at: time.Now()}
	d.mu.Unlock()
}

// pendingFor returns the session's pending writes, pruning ones past the TTL backstop.
func (d *Dashboard) pendingFor(pubkey string) map[string]pendingNode {
	out := map[string]pendingNode{}
	d.mu.Lock()
	m := d.pendingNodes[pubkey]
	for id, p := range m {
		if time.Since(p.at) > pendingTTL {
			delete(m, id)
			continue
		}
		out[id] = p
	}
	d.mu.Unlock()
	return out
}

// dropPending removes one overlay entry, called once the relay fetch confirms it
// (returns a version at least as new), so the overlay never masks a newer change.
func (d *Dashboard) dropPending(pubkey, id string) {
	d.mu.Lock()
	if m := d.pendingNodes[pubkey]; m != nil {
		delete(m, id)
	}
	d.mu.Unlock()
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
	// Fix the timestamp up front (publish preserves a preset created_at) so the
	// pending overlay can match the exact version that lands on relays and drop
	// itself once the fetch returns it, instead of leaning on the TTL. Keep it
	// STRICTLY greater than this node's last known version: created_at is
	// second-granularity, so a create+delete in the same second would otherwise tie,
	// and a re-fetched content event could then overwrite (resurrect) the tombstone.
	ev.CreatedAt = nostr.Now()
	if d.vault != nil {
		if prev, _ := d.vault.Get(sess.Pubkey, drive.NodeKind, id); prev != nil {
			ev.CreatedAt = monotonicStamp(ev.CreatedAt, prev.CreatedAt)
		}
	}
	if err := d.publishRetry(ctx, sess, ev); err != nil {
		return err
	}
	d.stashPending(sess.Pubkey, id, n, ev.CreatedAt)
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

// monotonicStamp returns a created_at strictly greater than a node's previous version:
// now normally, but prev+1 when now would tie or trail it. created_at is
// second-granularity, so a create+delete of the same node in one wall-clock second
// would otherwise share a timestamp, and a re-fetched content event could then
// overwrite (resurrect) the tombstone; this keeps the tombstone strictly newer.
func monotonicStamp(now, prev nostr.Timestamp) nostr.Timestamp {
	if now <= prev {
		return prev + 1
	}
	return now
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
	// Also NIP-09, best-effort, to free storage on relays that honor it. Fire it on
	// its own bounded background context so a slow or failing relay can't stack a
	// second retry budget onto the foreground delete: the tombstone above already
	// deleted the node reliably, this is a bonus.
	go func() {
		bg, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_ = d.publish(bg, sess, nostr.Event{
			Kind: 5,
			Tags: nostr.Tags{{"a", fmt.Sprintf("%d:%s:%s", drive.NodeKind, sess.Pubkey, id)}},
		})
	}()
	return nil
}

// hasDrive reports whether mutations should write drive nodes: a drive key exists.
// It matches driveActive's condition (a drive exists iff its key does) but is
// lighter, no full node fetch, so mutation handlers can cheaply choose the drive vs
// legacy write path and stay consistent with the rendered view.
// driveKeyCached reports whether the drive key is already unlocked (decrypted) in memory
// for this session, so a caller can use the drive without risking a signer round-trip.
func (d *Dashboard) driveKeyCached(pubkey string) bool {
	d.mu.Lock()
	_, ok := d.driveKeys[pubkey]
	d.mu.Unlock()
	return ok
}

func (d *Dashboard) hasDrive(ctx context.Context, sess *session.Session) bool {
	// Non-blocking: true if the drive key is already unlocked this session (cached) or its
	// event is in the durable vault (a local lookup, driveKeyKnownLocally). NEVER trigger a
	// signer/bunker decrypt here, this runs on the render's request goroutine, and a slow
	// bunker must not stall the paint. The actual unlock happens on demand (ensureDriveKey)
	// when a write needs it. ctx is unused now but kept for a stable signature.
	_ = ctx
	d.mu.Lock()
	_, cached := d.driveKeys[sess.Pubkey]
	d.mu.Unlock()
	return cached || d.driveKeyKnownLocally(sess.Pubkey)
}

// driveKeyKnownLocally reports whether this instance holds the session's drive-key
// event in its durable vault. It is a cheap, local, signer-free signal that "this pubkey
// has a drive", true even while the signer is still coming up and the key hasn't been
// decrypted yet, and durable across restarts (the vault persists). serveLibrary uses it
// to keep the reconnect banner up (rather than flashing the legacy passphrase) during
// that window, which the bare signerReady check misses. A genuinely keyless (legacy or
// fresh) user has no such event, so it stays false for them.
func (d *Dashboard) driveKeyKnownLocally(pubkey string) bool {
	if d.vault == nil {
		return false
	}
	ev, err := d.vault.Get(pubkey, appdata.Kind, appdata.NSDriveKey)
	return err == nil && ev != nil
}

// driveActive reports whether the drive-defined view should be used: a drive must
// exist for this session (a drive exists iff its key does). The encrypted drive is
// the default storage model; a session with no drive key yet is either a fresh
// operator (auto-initialized in doHydrate) or an un-migrated one still on the legacy
// view until they import.
func (d *Dashboard) driveActive(ctx context.Context, sess *session.Session) (*drive.Tree, bool) {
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
	if d.driveTreeFn != nil {
		return d.driveTreeFn(sess.Pubkey) // test seam
	}
	dk, ok := d.loadDriveKey(ctx, sess)
	if !ok {
		return nil, false
	}
	raw := d.cachedDriveNodes(ctx, sess, dk)
	nodes := make(map[string]drive.Node, len(raw))
	for id, fn := range raw {
		nodes[id] = fn.node
	}
	// Overlay recent local writes (create/edit/tombstone), so a just-made change
	// shows before relays index it. A pending write is dropped once the relay returns
	// a version at least as new (confirmation): that keeps it from masking a newer
	// change made elsewhere and from flickering at a fixed TTL.
	for id, p := range d.pendingFor(sess.Pubkey) {
		if fn, ok := raw[id]; ok && fn.ts >= p.createdAt {
			d.dropPending(sess.Pubkey, id)
			continue
		}
		nodes[id] = p.node
	}
	// Drop tombstoned nodes (deleted, from a pending tombstone or a propagated one).
	for id, n := range nodes {
		if n.Deleted {
			delete(nodes, id)
		}
	}
	return drive.BuildTree(nodes), true
}

// fetchedNode is a decrypted drive node plus the created_at of the event it came
// from, so the pending overlay can tell when the relay has caught up to a local write.
type fetchedNode struct {
	node drive.Node
	ts   nostr.Timestamp
}

type driveNodesEntry struct {
	nodes map[string]fetchedNode
	at    time.Time
}

// driveNodesTTL bounds how long a fetched node set is reused before a re-fetch. Short,
// since it only smooths repeat reads within a burst; any publish invalidates it.
const driveNodesTTL = 30 * time.Second

// cachedDriveNodes returns the user's decrypted drive nodes, fetching from relays only
// when the cache is stale. Both every render (tree assembly) and every mutation
// (target resolution by id/sha/path) go through this, so without the cache a single
// action would re-fetch and re-decrypt every node over the network, twice (once to
// resolve, once for the re-render). Any publish drops the entry (invalidateCacheFor),
// so a write is reflected on the next load. A fetch that returns empty while a prior
// non-empty snapshot exists is treated as a transient relay miss and the snapshot is
// kept: a genuinely emptied drive still carries tombstone events, so it is never
// actually empty, which makes an empty fetch a reliable signal of a relay hiccup.
func (d *Dashboard) cachedDriveNodes(ctx context.Context, sess *session.Session, dk [32]byte) map[string]fetchedNode {
	d.mu.Lock()
	e, have := d.driveNodes[sess.Pubkey]
	fresh := have && time.Since(e.at) < driveNodesTTL
	d.mu.Unlock()
	if fresh {
		return e.nodes
	}
	raw := map[string]fetchedNode{}
	for _, ev := range d.fetchDriveNodesVaulted(ctx, sess) {
		id, n, err := drive.ParseNode(ev, dk)
		if err != nil || id == "" {
			continue
		}
		raw[id] = fetchedNode{node: n, ts: ev.CreatedAt}
	}
	if have && len(raw) < len(e.nodes) {
		// A drive's node set only grows within a session (deletes are tombstones,
		// which are still events), so a fetch that returns *fewer* nodes than we last
		// saw is a partial/flaky relay read. Keep the last-good snapshot rather than
		// caching the shrunken one, which would make drivePending over-count and, worse,
		// let a re-run republish already-migrated nodes as duplicates.
		return e.nodes
	}
	d.mu.Lock()
	d.driveNodes[sess.Pubkey] = driveNodesEntry{nodes: raw, at: time.Now()}
	d.mu.Unlock()
	return raw
}
