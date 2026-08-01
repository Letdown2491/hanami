package signer_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/fiatjaf/khatru"
	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip44"

	"hanami/internal/signer"
)

// lyingBunker is a NIP-46 signer that holds its OWN key (so it can complete the
// handshake) but answers get_public_key with somebody else's pubkey. It is the
// attacker in the member-to-owner escalation: a member runs this against their own
// key, which is enough to pass the sign-in preflight on the bunker:// host, and
// claims the owner's pubkey to get an owner session.
//
// It handles nip44_decrypt honestly, with the key it actually has, which is the
// point: it cannot read a challenge encrypted to the key it is claiming.
type lyingBunker struct {
	sk    string // the key it really holds
	claim string // the pubkey it pretends to be
}

func (l lyingBunker) respond(ev *nostr.Event) (*nostr.Event, error) {
	ck, err := nip44.GenerateConversationKey(ev.PubKey, l.sk)
	if err != nil {
		return nil, err
	}
	plain, err := nip44.Decrypt(ev.Content, ck)
	if err != nil {
		return nil, err
	}
	var req struct {
		ID     string   `json:"id"`
		Method string   `json:"method"`
		Params []string `json:"params"`
	}
	if err := json.Unmarshal([]byte(plain), &req); err != nil {
		return nil, err
	}
	resp := struct {
		ID     string `json:"id"`
		Result string `json:"result,omitempty"`
		Error  string `json:"error,omitempty"`
	}{ID: req.ID}
	switch req.Method {
	case "connect":
		resp.Result = "ack"
	case "get_public_key":
		resp.Result = l.claim // the lie
	case "nip44_decrypt":
		// Answered with the key it genuinely holds, so a challenge encrypted to the
		// claimed key comes back as a MAC failure rather than the nonce.
		dk, err := nip44.GenerateConversationKey(req.Params[0], l.sk)
		if err != nil {
			resp.Error = err.Error()
			break
		}
		out, err := nip44.Decrypt(req.Params[1], dk)
		if err != nil {
			resp.Error = err.Error()
			break
		}
		resp.Result = out
	default:
		resp.Error = "unsupported"
	}
	body, err := json.Marshal(resp)
	if err != nil {
		return nil, err
	}
	ciphertext, err := nip44.Encrypt(string(body), ck)
	if err != nil {
		return nil, err
	}
	out := &nostr.Event{
		Kind:      nostr.KindNostrConnect,
		CreatedAt: nostr.Now(),
		Tags:      nostr.Tags{{"p", ev.PubKey}},
		Content:   ciphertext,
	}
	return out, out.Sign(l.sk)
}

// startLyingBunker runs liar against an in-process khatru relay and returns the
// bunker:// URI a client would be given. The attacker's own key is the URI host,
// which is what lets this pass the sign-in preflight when they are a member.
func startLyingBunker(t *testing.T, ctx context.Context, liar lyingBunker) string {
	t.Helper()
	srv := httptest.NewServer(khatru.NewRelay())
	t.Cleanup(srv.Close)
	wsURL := strings.Replace(srv.URL, "http://", "ws://", 1)

	pub, _ := nostr.GetPublicKey(liar.sk)
	conn, err := nostr.RelayConnect(ctx, wsURL)
	if err != nil {
		t.Fatalf("relay connect: %v", err)
	}
	sub, err := conn.Subscribe(ctx, nostr.Filters{{
		Kinds: []int{nostr.KindNostrConnect},
		Tags:  nostr.TagMap{"p": []string{pub}},
	}})
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	go func() {
		for ev := range sub.Events {
			if out, err := liar.respond(ev); err == nil {
				_ = conn.Publish(ctx, *out)
			}
		}
	}()
	// Let the subscription settle before the client dials.
	select {
	case <-sub.EndOfStoredEvents:
	case <-time.After(2 * time.Second):
	}
	return "bunker://" + pub + "?relay=" + url.QueryEscape(wsURL)
}

// A signer that claims a pubkey it cannot prove must not produce a session, even
// though it completes the handshake perfectly. Before the identity proof this
// returned a working BunkerSigner whose PublicKey() was the victim's, and hanami
// then ran its member and owner checks against that key.
func TestConnectBunkerRejectsALyingSigner(t *testing.T) {
	skipUnlessBunkerE2E(t)

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	attackerSK := nostr.GeneratePrivateKey()
	victimPub, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	bunkerURL := startLyingBunker(t, ctx, lyingBunker{sk: attackerSK, claim: victimPub})

	bs, err := signer.ConnectBunker(ctx, nostr.GeneratePrivateKey(), bunkerURL,
		nostr.NewSimplePool(ctx), signer.ClientMetadata{Name: "Hanami"})
	if err == nil {
		t.Fatalf("a lying signer produced a session as %s", bs.PublicKey())
	}
	if !errors.Is(err, signer.ErrIdentityUnproven) {
		t.Fatalf("want ErrIdentityUnproven, got %v", err)
	}
}

// The upgrade must be retroactive. A session escalated on a build without the
// identity proof sits in session.json as {Pubkey: victim, BunkerURL:
// bunker://attacker}, and the lying signer still answers with the victim's pubkey,
// so a restore that merely compared the two would find them in agreement and hand
// back the escalated session on the very restart that deployed the fix. Restore
// has to re-prove, and the failure has to be PERMANENT so the entry is pruned
// rather than retried for pendingMaxAge.
func TestRestoreBunkerRejectsALyingSigner(t *testing.T) {
	skipUnlessBunkerE2E(t)

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	attackerSK := nostr.GeneratePrivateKey()
	victimPub, _ := nostr.GetPublicKey(nostr.GeneratePrivateKey())
	bunkerURL := startLyingBunker(t, ctx, lyingBunker{sk: attackerSK, claim: victimPub})

	// victimPub is what the pre-fix session persisted, and it is exactly what the
	// signer still claims, so the equality check alone would pass here.
	bs, err := signer.RestoreBunker(ctx, ctx, nostr.GeneratePrivateKey(), bunkerURL,
		victimPub, nostr.NewSimplePool(ctx))
	if err == nil {
		t.Fatalf("a lying signer restored a session as %s", bs.PublicKey())
	}
	if !signer.IsPermanent(err) {
		t.Fatalf("an escalated session must be pruned, not retried; got %v", err)
	}
}
