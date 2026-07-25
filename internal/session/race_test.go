//go:build race

package session_test

// raceEnabled is true when the test binary is built with -race. The transient
// bunker-restore test drives go-nostr's nip46 BunkerClient over its SimplePool,
// which has internal data races (BunkerClient.RPC vs. SubscribeMany/
// NormalizeURL) unrelated to hanami. It is skipped under -race so
// `go test -race ./...` stays green for hanami's own code.
const raceEnabled = true
