package dashboard

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/session"
	"hanami/internal/signer"
)

func postForm(d *Dashboard, action, tok string, fields url.Values, h func(http.ResponseWriter, *http.Request)) {
	req := httptest.NewRequest(http.MethodPost, action, strings.NewReader(fields.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: tok})
	h(httptest.NewRecorder(), req)
}

// Phase 4b: the owner can set a member's quota through the admin handler.
func TestMembersQuotaSet(t *testing.T) {
	ownerSK := nostr.GeneratePrivateKey()
	ownerPK, _ := nostr.GetPublicKey(ownerSK)
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)

	memberPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	memberNpub, _ := nip19.EncodePublicKey(memberPK)

	d, sessions := ownerMemberDash(t, ownerNpub, memberNpub)
	sgn, _ := signer.NewLocal(ownerSK)
	ownerTok := sessions.Adopt(&session.Session{Pubkey: ownerPK, Signer: sgn})

	postForm(d, "/settings/members-edit", ownerTok,
		url.Values{"pubkey": {memberPK}, "gb": {"2"}}, d.MembersEdit)
	if got := d.cfg.MemberQuota(memberPK); got != 2_000_000_000 {
		t.Errorf("quota = %d, want %d", got, int64(2_000_000_000))
	}

	// A non-owner can't set quotas.
	memberTok := sessions.Adopt(&session.Session{Pubkey: memberPK})
	postForm(d, "/settings/members-edit", memberTok,
		url.Values{"pubkey": {memberPK}, "gb": {"9"}}, d.MembersEdit)
	if got := d.cfg.MemberQuota(memberPK); got != 2_000_000_000 {
		t.Errorf("non-owner must not change quota; got %d", got)
	}
}

// Purge removes a member and deletes the files only they own; keep leaves them.
func TestMembersRemovePurgeVsKeep(t *testing.T) {
	ownerSK := nostr.GeneratePrivateKey()
	ownerPK, _ := nostr.GetPublicKey(ownerSK)
	ownerNpub, _ := nip19.EncodePublicKey(ownerPK)

	aliceSK := nostr.GeneratePrivateKey()
	alicePK, _ := nostr.GetPublicKey(aliceSK)
	aliceNpub, _ := nip19.EncodePublicKey(alicePK)

	bobPK, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	bobNpub, _ := nip19.EncodePublicKey(bobPK)

	d, sessions := ownerMemberDash(t, ownerNpub, aliceNpub, bobNpub)
	sgn, _ := signer.NewLocal(ownerSK)
	ownerTok := sessions.Adopt(&session.Session{Pubkey: ownerPK, Signer: sgn})

	// solo is alice's alone; shared is owned by both alice and bob (same bytes).
	solo := seedBlob(t, d, d.store, alicePK, []byte("alice-solo-bytes"), "text/plain")
	shared := seedBlob(t, d, d.store, alicePK, []byte("shared-bytes"), "text/plain")
	seedBlob(t, d, d.store, bobPK, []byte("shared-bytes"), "text/plain")

	// Alice signs in, then the owner purges her.
	aliceTok := sessions.Adopt(&session.Session{Pubkey: alicePK})
	postForm(d, "/settings/members-remove", ownerTok,
		url.Values{"pubkey": {alicePK}, "mode": {"purge"}}, d.MembersRemove)

	if d.cfg.IsMember(alicePK) {
		t.Error("purge should drop membership")
	}
	if sessions.Session(aliceTok) != nil {
		t.Error("purge should evict the member's session")
	}
	if d.store.Has(solo) {
		t.Error("alice's solo blob should be purged")
	}
	if !d.store.Has(shared) {
		t.Error("shared blob must survive, bob still owns it")
	}

	// Now a keep-removal for bob: his shared blob stays.
	postForm(d, "/settings/members-remove", ownerTok,
		url.Values{"pubkey": {bobPK}, "mode": {"keep"}}, d.MembersRemove)
	if d.cfg.IsMember(bobPK) {
		t.Error("keep-remove should still drop membership")
	}
	if !d.store.Has(shared) {
		t.Error("keep must leave the removed member's files intact")
	}
}
