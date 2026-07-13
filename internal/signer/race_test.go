//go:build race

package signer_test

// raceEnabled is true when the test binary is built with -race. The bunker
// end-to-end tests drive go-nostr's nip46 BunkerClient over its SimplePool,
// which has internal data races (BunkerClient.RPC vs. SubscribeMany/
// NormalizeURL) unrelated to hanami. They are skipped under -race so
// `go test -race ./...` stays green for hanami's own code.
const raceEnabled = true
