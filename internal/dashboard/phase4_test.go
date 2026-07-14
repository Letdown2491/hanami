package dashboard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/session"
	"hanami/internal/signer"
)

// Phase 4a: the owner can add a member (live) and remove one, and removing evicts
// the member's active session.
func TestMembersAdminAddRemove(t *testing.T) {
	ownerSK := nostr.GeneratePrivateKey()
	ownerPK, _ := nostr.GetPublicKey(ownerSK)
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)

	d, sessions := ownerMemberDash(t, ownerNpub) // owner only
	sgn, _ := signer.NewLocal(ownerSK)
	ownerTok := sessions.Adopt(&session.Session{Pubkey: ownerPK, Signer: sgn})

	post := func(action, field, val, tok string) {
		req := httptest.NewRequest(http.MethodPost, action, strings.NewReader(field+"="+val))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
		rec := httptest.NewRecorder()
		if action == "/settings/members-add" {
			d.MembersAdd(rec, req)
		} else {
			d.MembersRemove(rec, req)
		}
	}

	newPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	newNpub, _ := nip19.EncodePublicKey(newPK)

	post("/settings/members-add", "npub", newNpub, ownerTok)
	if !d.cfg.IsMember(newPK) {
		t.Fatal("owner add should whitelist the npub live")
	}

	// The new member signs in, then the owner removes them: session evicted.
	newTok := sessions.Adopt(&session.Session{Pubkey: newPK})
	post("/settings/members-remove", "pubkey", newPK, ownerTok)
	if d.cfg.IsMember(newPK) {
		t.Fatal("owner remove should drop membership")
	}
	if sessions.Session(newTok) != nil {
		t.Error("removing a member should evict their active session")
	}
}

// A non-owner member cannot use the admin actions.
func TestMembersAdminOwnerOnly(t *testing.T) {
	ownerPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)

	memberSK := nostr.GeneratePrivateKey()
	memberPK, _ := nostr.GetPublicKey(memberSK)
	memberNpub, _ := nip19.EncodePublicKey(memberPK)

	d, sessions := ownerMemberDash(t, ownerNpub, memberNpub)
	sgn, _ := signer.NewLocal(memberSK)
	memberTok := sessions.Adopt(&session.Session{Pubkey: memberPK, Signer: sgn})

	newPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	newNpub, _ := nip19.EncodePublicKey(newPK)

	req := httptest.NewRequest(http.MethodPost, "/settings/members-add", strings.NewReader("npub="+newNpub))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: memberTok})
	d.MembersAdd(httptest.NewRecorder(), req)

	if d.cfg.IsMember(newPK) {
		t.Error("a non-owner member must not be able to add members")
	}
}
