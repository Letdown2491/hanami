package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/blobstore"
	"hanami/internal/blossom"
	"hanami/internal/config"
	"hanami/internal/folders"
	"hanami/internal/library"
	"hanami/internal/privatelist"
	"hanami/internal/session"
	"hanami/internal/signer"
)

func TestHealthState(t *testing.T) {
	cases := []struct {
		copies, target int
		want           string
	}{
		{0, 3, healthMissing},
		{1, 3, healthCritical},
		{2, 3, healthAtRisk},
		{3, 3, healthHealthy},
		{5, 3, healthHealthy},
		{1, 1, healthHealthy}, // target of 1: a single copy is fine
	}
	for _, c := range cases {
		if got := healthState(c.copies, c.target); got != c.want {
			t.Errorf("healthState(%d,%d)=%q want %q", c.copies, c.target, got, c.want)
		}
	}
}

func TestLibraryHealthBuckets(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, store := testDash(t, sessions) // RedundancyTarget 3
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())

	// Three local blobs; the HEAD-verified overlay gives them server placements, so
	// libraryHealth counts local + overlay-confirmed copies (this is exactly the
	// nostr.build case: /list under-reports, HEAD tells the truth).
	a := seedBlob(t, d, store, pk, []byte("aaaa"), "text/plain") // local + 2 servers → 3 → healthy
	b := seedBlob(t, d, store, pk, []byte("bbbb"), "text/plain") // local + 1 server → 2 → at-risk
	c := seedBlob(t, d, store, pk, []byte("cccc"), "text/plain") // local only → 1 → critical
	d.verified.record(pk, a, "https://s1", true)
	d.verified.record(pk, a, "https://s2", true)
	d.verified.record(pk, b, "https://s1", true)

	// A private entry whose ciphertext is not in the local store: 1 declared server
	// → critical, and counted once (the dedup path).
	priv := privatelist.PrivateList{Entries: []privatelist.PrivateEntry{
		{SHA256: "e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0", Servers: []string{"https://s1"}},
	}}
	// Drive-only: the three public blobs are library items only via drive nodes
	// (loose public files); the private entry rides along in the same tree.
	d.WithDrive(driveTreeFromLegacy(
		[]folders.Folder{{Path: "", SHAs: []string{a, b, c}}},
		priv,
	))

	npub, _ := nip19.EncodePublicKey(pk)
	readonlySession(t, sessions, npub)
	sess := sessions.Sessions()[0]
	// The member has these two servers (their blobs live there), so the achievable target
	// is 1 (built-in) + 2 = 3, matching RedundancyTarget 3: the buckets below are measured
	// against a target that is actually reachable.
	sess.Servers = []string{"https://s1", "https://s2"}

	sum := d.libraryHealth(context.Background(), sess)
	if sum.Target != 3 {
		t.Fatalf("effective target = %d, want 3 (built-in + 2 servers)", sum.Target)
	}
	if sum.Healthy != 1 || sum.AtRisk != 1 || sum.Critical != 2 {
		t.Fatalf("libraryHealth = %+v; want healthy 1, atrisk 1, critical 2", sum)
	}
	if sum.AllSafe() {
		t.Error("AllSafe should be false with at-risk files")
	}
	if sum.AtRiskTotal() != 3 {
		t.Errorf("AtRiskTotal = %d, want 3", sum.AtRiskTotal())
	}
}

// Repair mirrors an under-target blob to a reachable server that lacks it.
func TestRepairMirrorsUnderTarget(t *testing.T) {
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	sgn, err := signer.NewLocal(memberSK)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	url1, store1 := bootRemote(t, memberNpub) // has the blob
	url2, store2 := bootRemote(t, memberNpub) // lacks it → repair target

	data := []byte("keep me alive across servers 🌸")
	sha := blossom.SHA256Hex(data)
	if _, err := blossom.Upload(ctx, url1, data, "text/plain", sgn); err != nil {
		t.Fatal(err)
	}

	localDir := t.TempDir()
	cfg := memberConfig(t, localDir, memberNpub)
	cfg.RedundancyTarget = 3
	localStore, _ := blobstore.Open(localDir)
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	sessions.Adopt(&session.Session{Pubkey: memberPK, Signer: sgn, Servers: []string{url1, url2}})
	d := New(cfg, localStore, sessions, nil)

	// 1 copy (url1), target 3 → repair pulls into the built-in store (+1) and
	// mirrors to the reachable server that lacks it (+1) → 3 copies.
	it := &library.Item{SHA256: sha, Type: "text/plain", Servers: []string{url1}}
	if !d.repairOne(ctx, sessions.Sessions()[0], it, []string{url1}, []string{url1, url2}, 3) {
		t.Fatal("repairOne should have added copies")
	}
	if !localStore.Has(sha) {
		t.Error("repair should have pulled the blob into the built-in store")
	}
	if !store2.Has(sha) {
		t.Error("repair should have mirrored the blob to the reachable server2")
	}
	if !store1.Has(sha) {
		t.Error("source server1 should still have the blob")
	}
}

// A copy on a server advertising an imminent Sunset counts as a byte source but
// NOT toward the durable target, so repair tops up pre-emptively before it
// expires, and never wastes a mirror re-pushing to a server that already has it.
func TestRepairPreEmptiveOnSunset(t *testing.T) {
	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)
	sgn, err := signer.NewLocal(memberSK)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	url1, store1 := bootRemote(t, memberNpub) // has the blob, but "expiring soon"
	url2, store2 := bootRemote(t, memberNpub) // lacks it → durable repair target

	data := []byte("outlive the sunset 🌅")
	sha := blossom.SHA256Hex(data)
	if _, err := blossom.Upload(ctx, url1, data, "text/plain", sgn); err != nil {
		t.Fatal(err)
	}

	localDir := t.TempDir()
	cfg := memberConfig(t, localDir, memberNpub)
	cfg.RedundancyTarget = 2
	localStore, _ := blobstore.Open(localDir)
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	sessions.Adopt(&session.Session{Pubkey: memberPK, Signer: sgn, Servers: []string{url1, url2}})
	d := New(cfg, localStore, sessions, nil)

	// url1's copy is expiring → 0 durable copies, but it's still a valid source.
	// Target 2 → repair pulls into the built-in store (+1 durable) and mirrors to
	// url2 (+1 durable), reaching target without re-pushing to url1.
	it := &library.Item{SHA256: sha, Type: "text/plain", Servers: nil}
	if !d.repairOne(ctx, sessions.Sessions()[0], it, []string{url1}, []string{url1, url2}, 2) {
		t.Fatal("repairOne should have added durable copies ahead of the sunset")
	}
	if !localStore.Has(sha) {
		t.Error("repair should have pulled the blob into the built-in store")
	}
	if !store2.Has(sha) {
		t.Error("repair should have mirrored the blob to the durable server2")
	}
	if !store1.Has(sha) {
		t.Error("the expiring source server1 should still serve the blob for now")
	}
}

func TestRepairRequiresSigner(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	npub, _ := nip19.EncodePublicKey(pk)
	readonlySession(t, sessions, npub)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/app/repair", nil)
	d.Repair(rec, authReq(d, req))
	if rec.Code != http.StatusForbidden {
		t.Errorf("repair without signer = %d, want 403", rec.Code)
	}
}

// The panel renders the health breakdown.
func TestDurabilityPanel(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, store := testDash(t, sessions)
	pk, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	// Seed one local-only blob → 1 copy → critical at target 3. Drive-only: it
	// counts toward health only when a drive node references it (loose public file).
	solo := seedBlob(t, d, store, pk, []byte("solo"), "text/plain")
	d.WithDrive(driveTreeFromLegacy(
		[]folders.Folder{{Path: "", SHAs: []string{solo}}},
		privatelist.PrivateList{},
	))
	// Two servers → achievable target 3, so a single local copy genuinely reads as
	// critical (a second/third destination exists for it). Servers set at adopt time,
	// since the HTTP path reads a session snapshot (mutating it afterward wouldn't stick).
	sessions.Adopt(&session.Session{Pubkey: pk, Servers: []string{"https://s1", "https://s2"}})

	rec := httptest.NewRecorder()
	d.Durability(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/durability", nil)))
	body := rec.Body.String()
	if !strings.Contains(body, "Durability") || !strings.Contains(body, "critical") {
		t.Errorf("durability panel missing expected content:\n%s", body)
	}
}

func TestRedundancyTargetPersists(t *testing.T) {
	dir := t.TempDir()
	store, _ := blobstore.Open(dir)
	cfg := &config.Config{ServiceURL: "http://x", DataDir: dir, RedundancyTarget: 3}
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d := New(cfg, store, sessions, nil)

	if d.redundancyTarget() != 3 {
		t.Fatalf("default target = %d, want 3", d.redundancyTarget())
	}
	d.setRedundancyTarget(2)
	if d.redundancyTarget() != 2 {
		t.Errorf("after set = %d, want 2", d.redundancyTarget())
	}
	// Clamped to [1,10].
	d.setRedundancyTarget(99)
	if d.redundancyTarget() != 10 {
		t.Errorf("clamp high = %d, want 10", d.redundancyTarget())
	}
	d.setRedundancyTarget(0)
	if d.redundancyTarget() != 1 {
		t.Errorf("clamp low = %d, want 1", d.redundancyTarget())
	}

	// A fresh Dashboard on the same data_dir reloads the saved override.
	d.setRedundancyTarget(2)
	d2 := New(cfg, store, sessions, nil)
	if d2.redundancyTarget() != 2 {
		t.Errorf("persisted target not reloaded: got %d, want 2", d2.redundancyTarget())
	}
}

// A server location uses HEAD-verified placement, so a blob the server actually
// holds but under-reports in /list still shows under that server (and is counted).
func TestServerViewUsesOverlay(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, _ := testDash(t, sessions)
	pk := "member"
	srv := "https://s1"
	lib := library.Library{Items: []library.Item{
		{SHA256: "aa"},                         // s1 holds it but omits it from /list
		{SHA256: "bb", Servers: []string{srv}}, // s1 lists it
		{SHA256: "cc"},                         // not on s1 at all
	}}
	d.verified.record(pk, "aa", srv, true) // HEAD confirms s1 has "aa"

	pub, _ := d.scopeItems(pk, nil, lib, privatelist.PrivateList{}, map[string]*library.Item{}, srv, "", "")
	got := map[string]bool{}
	for _, it := range pub {
		got[it.SHA256] = true
	}
	if !got["aa"] || !got["bb"] {
		t.Errorf("server view should include HEAD-verified aa and listed bb; got %v", got)
	}
	if got["cc"] {
		t.Error("server view should exclude cc (not on s1)")
	}
}

func TestServerHoldsSlashInsensitive(t *testing.T) {
	if !serverHolds([]string{"https://s1/"}, "https://s1") {
		t.Error("serverHolds should match ignoring a trailing slash")
	}
	if serverHolds([]string{"https://s2"}, "https://s1") {
		t.Error("serverHolds should not match a different server")
	}
}

// SingleLocation must key on the ACHIEVABLE location count, not the clamped Target: a user
// with several servers who deliberately sets redundancy target=1 has real redundancy and
// must not be told they have only one copy.
func TestSingleLocationUsesAchievableNotTarget(t *testing.T) {
	if (durabilitySummary{Target: 1, Locations: 3}).SingleLocation() {
		t.Error("target=1 with 3 locations must not read as single-location")
	}
	if !(durabilitySummary{Target: 1, Locations: 1}).SingleLocation() {
		t.Error("one location must read as single-location")
	}
}
