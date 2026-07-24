package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"hanami/internal/drive"
	"hanami/internal/session"
	"hanami/internal/signer"

	"github.com/nbd-wtf/go-nostr"
)

// The pending overlay returns a recent write and prunes an expired one.
func TestPendingOverlayTTL(t *testing.T) {
	d, _ := testDash(t, session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }))
	pk := "pk-overlay"
	d.stashPending(pk, "n1", drive.Node{Type: drive.TypeFolder, Name: "A"}, 0)
	if got := d.pendingFor(pk); len(got) != 1 || got["n1"].node.Name != "A" {
		t.Fatalf("expected pending n1=A, got %+v", got)
	}
	// Force-expire the entry (past the TTL backstop); pendingFor should prune it.
	d.mu.Lock()
	e := d.pendingNodes[pk]["n1"]
	e.at = time.Now().Add(-2 * pendingTTL)
	d.pendingNodes[pk]["n1"] = e
	d.mu.Unlock()
	if got := d.pendingFor(pk); len(got) != 0 {
		t.Errorf("expired pending entry should be pruned, got %+v", got)
	}
}

// A cached drive key is returned without touching the signer or relays; forgetting
// it (logout) drops it, after which a keyless session (nil pool, no event) misses.
func TestLoadDriveKeyCacheAndForget(t *testing.T) {
	d, _ := testDash(t, session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }))
	sk := nostr.GeneratePrivateKey()
	ls, err := signer.NewLocal(sk)
	if err != nil {
		t.Fatal(err)
	}
	sess := &session.Session{Pubkey: ls.PublicKey(), Signer: ls}

	var want [32]byte
	want[0], want[31] = 7, 9
	d.driveKeys[sess.Pubkey] = want

	got, ok := d.loadDriveKey(context.Background(), sess)
	if !ok || got != want {
		t.Fatalf("cache hit: got %v ok=%v, want %v", got, ok, want)
	}

	d.forgetDriveKey(sess.Pubkey)
	// After forget: no cache, nil pool + no relays -> nothing to load -> miss.
	if _, ok := d.loadDriveKey(context.Background(), sess); ok {
		t.Error("expected miss after forgetDriveKey")
	}
}

func TestLoadDriveKeyReadOnlyAndNil(t *testing.T) {
	d, _ := testDash(t, session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }))
	if _, ok := d.loadDriveKey(context.Background(), nil); ok {
		t.Error("nil session should not load a key")
	}
	if _, ok := d.loadDriveKey(context.Background(), &session.Session{Pubkey: "x"}); ok {
		t.Error("signer-less session should not load a key")
	}
}

// fetchDriveNodes is guarded; loadDriveTree yields no tree when there is no drive
// key (nil pool means the key can't be loaded).
func TestDriveReadGuards(t *testing.T) {
	d, _ := testDash(t, session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }))
	if got := d.fetchDriveNodes(context.Background(), []string{"wss://r"}, "pk"); got != nil {
		t.Errorf("nil pool should yield no nodes, got %d", len(got))
	}
	sk := nostr.GeneratePrivateKey()
	ls, _ := signer.NewLocal(sk)
	sess := &session.Session{Pubkey: ls.PublicKey(), Signer: ls}
	if _, ok := d.loadDriveTree(context.Background(), sess); ok {
		t.Error("no drive key (nil pool) should yield no tree")
	}
}

// The encrypted drive is the default model: a cached drive key alone makes the drive
// active, there is no longer a config gate. driveActive assembles the tree from the
// key; with no relay pool it is empty but still active.
func TestDriveActiveWithKey(t *testing.T) {
	d, _ := testDash(t, session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }))
	sk := nostr.GeneratePrivateKey()
	ls, _ := signer.NewLocal(sk)
	sess := &session.Session{Pubkey: ls.PublicKey(), Signer: ls}
	var dk [32]byte
	dk[0] = 1
	d.driveKeys[sess.Pubkey] = dk

	if _, ok := d.driveActive(context.Background(), sess); !ok {
		t.Error("drive must be active once a drive key exists (drive is the default model)")
	}
}

// The write primitives fail gracefully without a relay pool (no panic); node
// construction itself is covered in the drive package.
func TestWritePrimitivesNoPool(t *testing.T) {
	d, _ := testDash(t, session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }))
	sk := nostr.GeneratePrivateKey()
	ls, _ := signer.NewLocal(sk)
	sess := &session.Session{Pubkey: ls.PublicKey(), Signer: ls, Relays: []string{"wss://r"}}

	if _, err := d.createNode(context.Background(), sess, drive.Node{Type: drive.TypeFolder, Name: "X", Parent: drive.Root}); err == nil {
		t.Error("createNode should error without a relay pool")
	}
	if err := d.deleteNode(context.Background(), sess, "abc"); err == nil {
		t.Error("deleteNode should error without a relay pool")
	}
	if err := d.deleteNode(context.Background(), &session.Session{Pubkey: "x"}, "abc"); err == nil {
		t.Error("deleteNode should error for a signer-less session")
	}
}

// The pending overlay is dropped once the cached fetch carries a version at least as
// new (confirmation): a stale pending must not mask a newer change, and a newer
// pending must still overlay an older fetched version.
func TestPendingOverlayConfirmation(t *testing.T) {
	d, _ := testDash(t, session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }))
	sk := nostr.GeneratePrivateKey()
	ls, _ := signer.NewLocal(sk)
	sess := &session.Session{Pubkey: ls.PublicKey(), Signer: ls}
	var dk [32]byte
	dk[0] = 1
	d.driveKeys[sess.Pubkey] = dk

	// Seed a fresh cached fetch: folder "n1" named "new" at created_at 100.
	d.mu.Lock()
	d.driveNodes[sess.Pubkey] = driveNodesEntry{
		nodes: map[string]fetchedNode{"n1": {node: drive.Node{Type: drive.TypeFolder, Name: "new", Parent: drive.Root}, ts: 100}},
		at:    time.Now(),
	}
	d.mu.Unlock()

	// A stale pending (created_at 50 < the fetched 100) must be dropped, not overlaid.
	d.stashPending(sess.Pubkey, "n1", drive.Node{Type: drive.TypeFolder, Name: "old", Parent: drive.Root}, 50)
	tr, ok := d.loadDriveTree(context.Background(), sess)
	if !ok {
		t.Fatal("expected a tree")
	}
	if fs := tr.ChildFolders(drive.Root); len(fs) != 1 || fs[0].Node.Name != "new" {
		t.Fatalf("confirmed relay version should win, got %+v", fs)
	}
	if _, still := d.pendingFor(sess.Pubkey)["n1"]; still {
		t.Error("a confirmed pending entry should have been dropped")
	}

	// A newer pending (created_at 150 > the fetched 100) still overlays.
	d.stashPending(sess.Pubkey, "n1", drive.Node{Type: drive.TypeFolder, Name: "newer", Parent: drive.Root}, 150)
	tr, _ = d.loadDriveTree(context.Background(), sess)
	if fs := tr.ChildFolders(drive.Root); len(fs) != 1 || fs[0].Node.Name != "newer" {
		t.Fatalf("newer pending should overlay the older fetched version, got %+v", fs)
	}
}

// A fetch that comes back empty (here: nil pool) must not blank an existing non-empty
// snapshot: an established drive always carries tombstone events, so an empty fetch is
// a transient relay miss, and the last good snapshot is kept.
func TestCachedDriveNodesKeepsSnapshotOnEmptyFetch(t *testing.T) {
	d, _ := testDash(t, session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }))
	sk := nostr.GeneratePrivateKey()
	ls, _ := signer.NewLocal(sk)
	sess := &session.Session{Pubkey: ls.PublicKey(), Signer: ls, Relays: []string{"wss://r"}}
	var dk [32]byte
	dk[0] = 1

	// A stale (past-TTL) but non-empty snapshot.
	d.mu.Lock()
	d.driveNodes[sess.Pubkey] = driveNodesEntry{
		nodes: map[string]fetchedNode{"n1": {node: drive.Node{Type: drive.TypeFolder, Name: "keep"}, ts: 1}},
		at:    time.Now().Add(-2 * driveNodesTTL),
	}
	d.mu.Unlock()

	got := d.cachedDriveNodes(context.Background(), sess, dk) // nil pool -> empty fetch
	if len(got) != 1 || got["n1"].node.Name != "keep" {
		t.Fatalf("transient empty fetch should keep the last snapshot, got %+v", got)
	}
}

// While a migration is running, mutation handlers must be refused (409) so a
// concurrent write can't be lost to, or resurrected by, the migration's snapshot.
func TestRefuseWhenImporting(t *testing.T) {
	d, _ := testDash(t, session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }))
	sess := &session.Session{Pubkey: "pk-import"}

	if d.importBusy(sess) {
		t.Fatal("no migration running: should not be busy")
	}
	d.migrateMu.Lock()
	d.migrateBy[sess.Pubkey] = migrateStatus{Running: true}
	d.migrateMu.Unlock()
	if !d.importBusy(sess) {
		t.Fatal("migration running: should be busy")
	}
	rec := httptest.NewRecorder()
	if !d.refuseWhenImporting(rec, sess) || rec.Code != http.StatusConflict {
		t.Errorf("expected refusal with 409, got refused=%v code=%d", d.refuseWhenImporting(rec, sess), rec.Code)
	}
	// A different member is unaffected.
	if d.importBusy(&session.Session{Pubkey: "other"}) {
		t.Error("another member should not be blocked by this migration")
	}
}

// A cached drive key lets loadDriveTree assemble an (empty, since no relay) tree.
func TestLoadDriveTreeWithCachedKey(t *testing.T) {
	d, _ := testDash(t, session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }))
	sk := nostr.GeneratePrivateKey()
	ls, _ := signer.NewLocal(sk)
	sess := &session.Session{Pubkey: ls.PublicKey(), Signer: ls}
	var dk [32]byte
	dk[0] = 1
	d.driveKeys[sess.Pubkey] = dk

	tr, ok := d.loadDriveTree(context.Background(), sess)
	if !ok || tr == nil {
		t.Fatal("cached key should yield a (possibly empty) tree")
	}
	if len(tr.Children("root")) != 0 {
		t.Error("no nodes fetched (nil pool) -> empty root")
	}
}

// driveKeyProbe must report authoritative=FALSE when it can't confirm absence (no pool,
// no relays, or no EOSE), so ensureDriveKey refuses to mint a divergent drive key on an
// inconclusive read rather than orphaning an existing drive (F5). A socket that merely
// connects is no longer enough; a relay must reach end-of-stored.
func TestDriveKeyProbeInconclusive(t *testing.T) {
	d, _ := testDash(t, session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }))
	if ev, authoritative := d.driveKeyProbe(context.Background(), nil, "pk"); ev != nil || authoritative {
		t.Error("no relays: absence must be inconclusive (authoritative=false)")
	}
	if ev, authoritative := d.driveKeyProbe(context.Background(), []string{"wss://x.example"}, "pk"); ev != nil || authoritative {
		t.Error("no pool: absence is unconfirmed, must report authoritative=false")
	}
}
