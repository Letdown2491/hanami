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

func TestSummarizeBuckets(t *testing.T) {
	d := &Dashboard{cfg: &config.Config{RedundancyTarget: 3}}
	lib := library.Library{Items: []library.Item{
		{SHA256: "a", Servers: []string{"s1", "s2", "s3"}},        // 3 → healthy
		{SHA256: "b", Servers: []string{"s1", "s2"}},              // 2 → at-risk
		{SHA256: "c", Servers: []string{"s1"}},                    // 1 → critical
		{SHA256: "d", Servers: []string{"s1", "s2"}, Local: true}, // 3 → healthy
	}}
	priv := privatelist.PrivateList{Entries: []privatelist.PrivateEntry{
		{SHA256: "e", Servers: []string{"s1"}}, // 1 → critical (not in lib)
		{SHA256: "a", Servers: nil},            // already counted via lib → skipped
	}}
	sum := d.summarize(nil, lib, priv)
	if sum.Healthy != 2 || sum.AtRisk != 1 || sum.Critical != 2 {
		t.Fatalf("summary = %+v; want healthy 2, atrisk 1, critical 2", sum)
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
	_, _ = sessions.ConnectReadOnly(context.Background(), npub)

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
	// Seed one local-only blob → 1 copy → critical at target 3.
	_ = seedBlob(t, d, store, pk, []byte("solo"), "text/plain")
	npub, _ := nip19.EncodePublicKey(pk)
	_, _ = sessions.ConnectReadOnly(context.Background(), npub)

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
