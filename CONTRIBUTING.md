# Contributing to hanami

Thanks for your interest in hanami, a self-hosted Blossom + Nostr media server and file manager. Contributions, bug reports, and ideas are welcome.

## Ground rules

- **Security issues do not go here.** Report them privately, see [SECURITY.md](SECURITY.md).
- Open an issue to discuss a non-trivial change before writing it, so we don't both spend effort on something that won't merge.
- Keep pull requests focused: one logical change per PR, with a clear description of what and why.

## Project shape

- Pure **Go**, and it stays **CGO-free** (a static binary must cross-compile for the five release targets: linux/amd64, linux/arm64, darwin/amd64, darwin/arm64, and windows/amd64). Don't introduce a dependency that requires cgo (this rules out, for example, the C SQLite driver, hanami uses the pure-Go `modernc.org/sqlite`).
- The UI is server-rendered hypermedia (hext.js / helm.js) with essentially no client-side JavaScript framework. Prefer a server-side solution to a client-side one.
- Match the surrounding code: naming, error handling, and especially comment density and tone. Read the neighbouring file before adding to it.

## Building and running

```sh
go build ./...
go run ./cmd/hanami -config config.toml
```

Copy the example config in the README, set at least `owner_npub`, and run it. Everything else (data dir, keys, SQLite files) is created on first run. Put it behind a TLS reverse proxy before exposing it, hanami warns at startup if you don't.

## Before you push

The CI runs all of these, and they must pass. Run them locally first:

```sh
gofmt -l .                                                    # must print nothing
go vet ./...
go run honnef.co/go/tools/cmd/staticcheck@2025.1 ./...
go test ./...
go test -race ./...
go run golang.org/x/vuln/cmd/govulncheck@latest ./...
```

- **gofmt**: all code is gofmt-clean.
- **Tests**: new behavior needs tests; a bug fix should come with a test that fails without it. Tests are offline and deterministic (no live network).
- **Blossom wire changes**: if you touch the wire surface (`internal/dashboard/blossomguard.go`, `upload.go`, `wireauth.go`, `wirelist.go`, `mirror.go`, `csrf.go`, or `internal/server/server.go`), also run [blossom-compliance](https://github.com/hzrd149/blossom-compliance) against a scratch instance whose `owner_npub` is the suite's signing key (`BLOSSOM_TEST_SK=<hex> bun run cli.ts <url>`), since hanami rejects uploads from unwhitelisted keys. Expect no warnings and no failures. `go test` alone cannot catch a spec regression.
- **No em dashes** in code, comments, docs, or UI copy (a project style preference).

## Commit messages

Write a one-line summary of the change, then a body explaining the reasoning ("why", not just "what"). Reference the issue if there is one.

## Licensing

By contributing you agree that your contributions are licensed under the project's [MIT license](LICENSE).
