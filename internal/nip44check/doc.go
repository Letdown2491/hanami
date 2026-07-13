// Package nip44check holds the NIP-44 v2 conformance test: it runs the official
// paulmillr/nip44 reference vectors (testdata/nip44.vectors.json) through the
// go-nostr nip44 implementation the daemon depends on. NIP-44 underpins the
// private library, the NIP-46 transport, and sealed DMs — so this one test
// guards the crypto the whole self-encrypted path relies on.
//
// It is intentionally test-only; there is no runtime code here.
package nip44check
