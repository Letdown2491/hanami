package shares

import (
	"path/filepath"
	"testing"
	"time"
)

func TestStoreCRUDAndPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shares.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	sh, err := s.Create(Share{Owner: "alice", SHA: "aa", Name: "f.txt", Created: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if sh.ID == "" {
		t.Fatal("no id assigned")
	}
	if got, ok := s.Get(sh.ID); !ok || got.SHA != "aa" {
		t.Fatal("get after create failed")
	}

	// Persistence: a reopened store sees the share.
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s2.Get(sh.ID); !ok {
		t.Fatal("share did not persist across reopen")
	}
	// List is scoped to the owner.
	if len(s2.List("alice")) != 1 || len(s2.List("bob")) != 0 {
		t.Fatal("List is not owner-scoped")
	}
	// Only the owner can revoke.
	if s2.Revoke(sh.ID, "bob") {
		t.Fatal("a non-owner revoked the share")
	}
	if !s2.Revoke(sh.ID, "alice") {
		t.Fatal("owner revoke failed")
	}
	if g, _ := s2.Get(sh.ID); !g.Revoked || g.Active(time.Now()) {
		t.Fatal("revoked share should be inactive")
	}
}

func TestExpiryAndActive(t *testing.T) {
	now := time.Unix(1000, 0)
	if (Share{Expiry: 0}).Expired(now) {
		t.Error("0 expiry should never expire")
	}
	if f := (Share{Expiry: 2000}); f.Expired(now) || !f.Active(now) {
		t.Error("a future expiry should be active")
	}
	if p := (Share{Expiry: 500}); !p.Expired(now) || p.Active(now) {
		t.Error("a past expiry should be inactive")
	}
	if (Share{Revoked: true}).Active(now) {
		t.Error("a revoked share is never active")
	}
}
