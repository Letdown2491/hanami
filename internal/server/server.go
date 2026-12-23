// Package server wires hanami's Blossom surface: khatru/blossom mounted on a
// relay, backed by the content-addressed store, and gated to the configured
// trusted group through the Reject* hooks. Extracted from main so both the
// command and the integration tests build the same server.
package server

import (
	"context"

	"github.com/fiatjaf/khatru"
	"github.com/fiatjaf/khatru/blossom"
	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/blobstore"
	hblossom "hanami/internal/blossom"
	"hanami/internal/config"
)

// New builds the hanami relay + Blossom server. It returns the BlossomServer too
// so callers (tests) can adjust ServiceURL once the listen address is known.
func New(cfg *config.Config, store *blobstore.Store) (*khatru.Relay, *blossom.BlossomServer) {
	relay := khatru.NewRelay()
	// hanami serves its own NIP-11 document (dashboard.serveRelayInfo) so it can omit unset
	// optional fields, which go-nostr's info struct would otherwise emit as validator-
	// rejected empty strings. These stay set for khatru's internal use / consistency.
	relay.Info.Name = "hanami"
	relay.Info.Description = "Your own encrypted drive on Nostr + Blossom, self-hosted and shareable with people you trust."
	relay.Info.Software = "https://github.com/Letdown2491/hanami"

	bl := blossom.New(relay, cfg.ServiceURL)
	bl.Store = store
	bl.StoreBlob = append(bl.StoreBlob, store.StoreBlob)
	bl.LoadBlob = append(bl.LoadBlob, store.LoadBlob)
	bl.DeleteBlob = append(bl.DeleteBlob, store.DeleteBlob)

	// The trusted-group gate. khatru has already verified the BUD-11 auth event's
	// signature, id, and expiration before these run, so membership is all that's
	// left, torii's private-membership model as khatru/blossom hooks.
	memberGate := func(auth *nostr.Event) (reject bool, reasonMsg string, code int) {
		if auth == nil {
			return true, "authorization required: sign a Blossom (kind 24242) event", 401
		}
		// NOTE: token audience (the `server` tag, i.e. rejecting a token signed for
		// another server and replayed here) is NOT checked in these hooks. They
		// receive no request, so they cannot consult the instance's own identity the
		// way dashboard.blossomGuard does, and that guard fronts every wire request
		// in production. Every path this gate serves is audience-checked there:
		// PUT and HEAD /upload plus GET /list (owned outright), DELETE, and blob
		// GET/HEAD on a private instance. Keep it that way when adding a hook, and
		// note the corollary: a BARE server.New relay (what
		// internal/blossom/integration_test.go mounts) has no replay protection at
		// all, so don't mount one where untrusted clients can reach it.
		if !cfg.IsMemberOrPeer(auth.PubKey) {
			return true, "not a member or authorized peer of this hanami instance", 403
		}
		return false, "", 0
	}

	// SHADOWED IN PRODUCTION, like RejectList: dashboard's blossomGuard routes
	// PUT/HEAD /upload to UploadInbound before khatru sees them, so this hook runs
	// only when the bare relay is mounted (integration tests). Kept so a bare
	// server.New relay is never an open upload endpoint; its quota policy must stay
	// in lockstep with dashboard.keepLocal and uploadWouldAccept: change them together.
	bl.RejectUpload = append(bl.RejectUpload,
		func(ctx context.Context, auth *nostr.Event, size int, ext string) (bool, string, int) {
			if reject, msg, code := memberGate(auth); reject {
				return reject, msg, code
			}
			// Storage quota. This hook runs before khatru reads and hashes the body,
			// so the real sha isn't known yet and the auth event's "x" tag is
			// client-declared and unverified. We therefore grant NO dedup credit here
			// (passing "" sha): trusting "x" would let a member declare an owned sha and
			// upload unlimited new bytes past their quota. 0 quota = unlimited. Members
			// use their per-member quota; an authorized peer (not a member) uses the
			// per-peer / global peer-backup cap.
			quota := cfg.QuotaFor(auth.PubKey)
			if store.OverQuota(auth.PubKey, "", int64(size), quota) {
				return true, "storage quota exceeded", 413
			}
			// Aggregate peer-backup ceiling: across ALL authorized peers, so N peers
			// can't each fill a per-peer quota and collectively exceed the operator's
			// intended total. Members are bounded by their own quota, not this.
			if !cfg.IsMember(auth.PubKey) &&
				store.OverPeerBackupTotal(cfg.PeerPubkeys(), cfg.PeerBackupTotal, int64(size)) {
				return true, "aggregate peer-backup storage is full", 413
			}
			return false, "", 0
		})
	// The missing/invalid-token wire shape is pre-handled by dashboard's
	// blossomGuard (khatru's delete handler nil-derefs on a nil auth before this
	// hook runs); membership, x-tag, and existence policy live here.
	bl.RejectDelete = append(bl.RejectDelete,
		func(ctx context.Context, auth *nostr.Event, sha256, ext string) (bool, string, int) {
			if reject, msg, code := memberGate(auth); reject {
				return reject, msg, code
			}
			// BUD-02: the delete token must commit to this exact blob. khatru alone
			// also honors a bare `server` tag, which would let a leaked single-blob
			// delete token remove any of the holder's blobs.
			if !hblossom.TokenCoversBlob(auth, sha256) {
				return true, "authorization has no \"x\" tag for this blob", 403
			}
			// BUD-12: deleting a blob that doesn't exist is a 404, not khatru's
			// silent no-op 200 (Store.Delete on an absent row succeeds).
			if bd, err := store.Get(ctx, sha256); err == nil && bd == nil {
				return true, "blob not found", 404
			}
			return false, "", 0
		})
	// SHADOWED IN PRODUCTION: dashboard's blossomGuard routes every GET /list to
	// ListInbound (BUD-12 pagination) before khatru sees it, so this hook runs
	// only when the bare relay is mounted (integration tests). Kept so a bare
	// server.New relay never serves an ungated list; its policy (member +
	// own-list-only) must stay in lockstep with ListInbound: change both.
	bl.RejectList = append(bl.RejectList,
		func(ctx context.Context, auth *nostr.Event, pubkey string) (bool, string, int) {
			if reject, msg, code := memberGate(auth); reject {
				return reject, msg, code
			}
			// Isolation: a member may only enumerate their own blobs. Reads-by-hash
			// stay public (media embeds), but listing which hashes another member owns
			// must not leak. khatru lists exactly the path pubkey, so gate on identity.
			if auth.PubKey != pubkey {
				return true, "you can only list your own blobs", 403
			}
			return false, "", 0
		})
	// DEFENSE IN DEPTH ONLY: on a private instance blossomGuard already 401s every
	// non-member blob GET/HEAD before khatru sees it, so in production this hook
	// only ever passes requests the guard admitted. It stays registered because the
	// public-read policy is runtime-mutable (the Settings toggle) and a bare relay
	// must not serve reads ungated.
	bl.RejectGet = append(bl.RejectGet,
		func(ctx context.Context, auth *nostr.Event, sha256, ext string) (bool, string, int) {
			if cfg.AllowPublicReadsNow() {
				return false, "", 0
			}
			return memberGate(auth)
		})

	return relay, bl
}
