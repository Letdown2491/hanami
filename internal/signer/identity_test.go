package signer

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip44"
)

// keySigner is an honest signer: it decrypts with the user key it actually holds,
// exactly as nip46.StaticKeySigner does for nip44_decrypt.
type keySigner struct{ sk string }

func (k keySigner) NIP44Decrypt(_ context.Context, peer, ciphertext string) (string, error) {
	ck, err := nip44.GenerateConversationKey(peer, k.sk)
	if err != nil {
		return "", err
	}
	return nip44.Decrypt(ciphertext, ck)
}

// answerSigner replies with a fixed string instead of decrypting anything.
type answerSigner struct{ answer string }

func (a answerSigner) NIP44Decrypt(context.Context, string, string) (string, error) {
	return a.answer, nil
}

// errSigner refuses the challenge outright.
type errSigner struct{}

func (errSigner) NIP44Decrypt(context.Context, string, string) (string, error) {
	return "", errors.New("nip44_decrypt not supported")
}

// failSigner fails the test if the challenge is issued at all.
type failSigner struct{ t *testing.T }

func (f failSigner) NIP44Decrypt(context.Context, string, string) (string, error) {
	f.t.Helper()
	f.t.Error("no challenge should be issued when the handshake already proved the key")
	return "", nil
}

func newKey(t *testing.T) (sk, pk string) {
	t.Helper()
	sk = nostr.GeneratePrivateKey()
	pk, err := nostr.GetPublicKey(sk)
	if err != nil {
		t.Fatalf("GetPublicKey: %v", err)
	}
	return sk, pk
}

// THE regression guard for the privilege escalation. NIP-46 lets a signer report a
// user pubkey different from the remote-signer pubkey, and `get_public_key` is an
// unauthenticated assertion, so before this proof a member could point hanami at
// their OWN bunker (passing the member preflight on the URI host) and have it
// answer get_public_key with the owner's pubkey. The member check then passed on a
// key they never held, and they got an owner session. The claimed key must be
// proven, not taken on the signer's word.
func TestProveIdentityRejectsAKeyTheSignerDoesNotHold(t *testing.T) {
	clientSK, _ := newKey(t)
	attackerSK, attackerPub := newKey(t) // the member's own signer: a real key they DO hold
	_, ownerPub := newKey(t)             // the key they want to claim

	err := proveIdentity(context.Background(), keySigner{attackerSK}, clientSK, attackerPub, ownerPub)
	if !errors.Is(err, ErrIdentityUnproven) {
		t.Fatalf("claiming a key the signer does not hold must fail with ErrIdentityUnproven, got %v", err)
	}
}

// A multi-user signer (nsecbunker-style, where the remote-signer key is not the
// user key) is legitimate and must still work, as long as it can prove the user
// key. This is what stops the fix from being "reject any mismatch", which would
// have broken those signers.
func TestProveIdentityAcceptsAProvenMultiUserSigner(t *testing.T) {
	clientSK, _ := newKey(t)
	_, bunkerPub := newKey(t) // remote-signer pubkey, the bunker:// host
	userSK, userPub := newKey(t)

	if err := proveIdentity(context.Background(), keySigner{userSK}, clientSK, bunkerPub, userPub); err != nil {
		t.Fatalf("a signer that can prove the claimed user key must be accepted: %v", err)
	}
}

// The single-key case (nsec.app, Amber) is already proven by the handshake, since
// every NIP-46 response is encrypted to the target key. Issuing a challenge anyway
// would cost a round trip and, on many signers, a second approval prompt on every
// sign-in. Assert we don't.
func TestProveIdentitySkipsTheChallengeWhenTheHandshakeProvedIt(t *testing.T) {
	clientSK, _ := newKey(t)
	_, userPub := newKey(t)

	if err := proveIdentity(context.Background(), failSigner{t}, clientSK, userPub, userPub); err != nil {
		t.Fatalf("claimed == target must be accepted without a challenge: %v", err)
	}
}

// get_public_key returns the raw RPC string with no validation in go-nostr, so
// this is the first place a non-pubkey answer is caught. Left unchecked it would
// become a Session.Pubkey and be compared against the member list.
func TestProveIdentityRejectsANonPubkeyAnswer(t *testing.T) {
	clientSK, _ := newKey(t)
	_, target := newKey(t)

	for _, claimed := range []string{"", "not-a-pubkey", strings.Repeat("z", 64)} {
		if err := proveIdentity(context.Background(), failSigner{t}, clientSK, target, claimed); !errors.Is(err, ErrIdentityUnproven) {
			t.Errorf("claimed %q: want ErrIdentityUnproven, got %v", claimed, err)
		}
	}
}

// A proof that never completed is NOT a verdict. Restore prunes a session on a
// permanent failure, so if an unreachable signer were reported as one that lied,
// a relay outage during startup would sign every bunker user out for good instead
// of retrying them.
func TestProveIdentityTreatsATimeoutAsIncompleteNotAsALie(t *testing.T) {
	clientSK, _ := newKey(t)
	_, target := newKey(t)
	_, claimed := newKey(t)

	// HandshakeTimeout is a var so tests can shrink it; the proof bounds itself with it.
	defer func(old time.Duration) { HandshakeTimeout = old }(HandshakeTimeout)
	HandshakeTimeout = 50 * time.Millisecond

	err := proveIdentity(context.Background(), stalledSigner{}, clientSK, target, claimed)
	if err == nil {
		t.Fatal("a signer that never answers must still fail the proof")
	}
	if errors.Is(err, ErrIdentityUnproven) || IsPermanent(err) {
		t.Errorf("a proof that did not complete must be retryable, got %v", err)
	}
}

// stalledSigner never answers: it blocks until the proof's own deadline fires,
// like a signer whose relay is unreachable.
type stalledSigner struct{}

func (stalledSigner) NIP44Decrypt(ctx context.Context, _, _ string) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

// A signer that answers the challenge with something other than the nonce, or
// refuses it, proves nothing and must not yield a session.
func TestProveIdentityRejectsAWrongOrRefusedAnswer(t *testing.T) {
	clientSK, _ := newKey(t)
	_, target := newKey(t)
	_, claimed := newKey(t)

	for name, dec := range map[string]nip44Decrypter{
		"wrong answer": answerSigner{"beadfeed"},
		"empty answer": answerSigner{""},
		"refused":      errSigner{},
	} {
		if err := proveIdentity(context.Background(), dec, clientSK, target, claimed); !errors.Is(err, ErrIdentityUnproven) {
			t.Errorf("%s: want ErrIdentityUnproven, got %v", name, err)
		}
	}
}

// Each proof must use a fresh nonce, or a signer that once answered honestly could
// replay that answer forever.
func TestProveIdentityUsesAFreshNonceEachTime(t *testing.T) {
	clientSK, _ := newKey(t)
	_, target := newKey(t)
	userSK, userPub := newKey(t)

	var seen []string
	rec := recordingSigner{inner: keySigner{userSK}, seen: &seen}
	for range 3 {
		if err := proveIdentity(context.Background(), rec, clientSK, target, userPub); err != nil {
			t.Fatalf("proveIdentity: %v", err)
		}
	}
	if len(seen) != 3 {
		t.Fatalf("challenges issued = %d, want 3", len(seen))
	}
	if seen[0] == seen[1] || seen[1] == seen[2] || seen[0] == seen[2] {
		t.Error("the same challenge nonce was reused across proofs")
	}
}

type recordingSigner struct {
	inner keySigner
	seen  *[]string
}

func (r recordingSigner) NIP44Decrypt(ctx context.Context, peer, ciphertext string) (string, error) {
	plain, err := r.inner.NIP44Decrypt(ctx, peer, ciphertext)
	*r.seen = append(*r.seen, plain)
	return plain, err
}
