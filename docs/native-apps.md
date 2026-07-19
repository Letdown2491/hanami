# hanami native apps (desktop + Android): feasibility & shape

Status: explored, not scheduled. An unscheduled direction, likely post-public
(after 0.9.0). Decided 2026-07-19.

The goal is a **native desktop and Android app that each embed the full hanami**
(including the built-in Blossom server), not a thin client pointed at a remote
server. Each app runs its own local hanami instance and stores/serves your files
on-device, then replicates out to your servers/peers.

## Why it's tractable (verified in the code)

- **100% pure Go, zero CGO**, even the database is `modernc.org/sqlite` (pure-Go
  SQLite, in go.mod). So the daemon cross-compiles to every desktop target AND
  `android/arm64` with no native-toolchain pain.
- **The UI is a complete server-rendered web app** (hext/helm over HTTP), so it's
  reused as-is inside a native webview. There is no separate native UI to build.

## Architecture (both platforms, same shape)

Bundle the hanami binary, run it on loopback (`127.0.0.1:<port>`), and point a
native webview at it. The "built-in Blossom server" is free: it's just the same
hanami running locally. One shared Go core, thin platform shells.

## Desktop: small-to-moderate

- **Wails** (Go-native shell + webview) around the existing core; Go cross-compiles
  to Windows / macOS / Linux directly.
- Reused: essentially all of hanami.
- New work: packaging (installers, code signing per-OS, auto-update), a
  window / tray / file dialogs, and the signer (below).

## Android: medium

Feasible precisely because hanami is pure-Go and because Android (unlike iOS)
allows localhost servers and long-running foreground services.

- Compile the Go server for `android/arm64` (gomobile `.aar`, or a bundled binary),
  run it in a **foreground service** (persistent notification) so the OS won't kill
  it, and show the UI in a **WebView** at the local port.
- Android-specific work: foreground-service lifecycle; app-scoped storage for the
  blob store + SQLite (point `data_dir` at the app files dir; mind scoped-storage
  and that large media counts against the app); **battery / Doze** handling for the
  durability scrub + peer-replication loops; and the NIP-55 signer.
- **iOS is out of scope**: the App Store fights persistent background servers, so
  Android is the right mobile target.

## Signer model (decided)

The `signer.Signer` interface is tiny, four methods: `PublicKey`, `SignEvent`,
`NIP44Encrypt`, `NIP44Decrypt`. hanami also already ships an async **external-signer
bridge**, `internal/browsersign` (the daemon enqueues each sign/encrypt request, an
external holder performs it and posts the result back, appearing to every handler as
an ordinary `Signer`). That pattern is the template for NIP-55.

- **Desktop = NIP-46 bunker + keychain.**
  - Bunker: `internal/signer/bunker.go` already exists and is platform-agnostic
    (relay-based). Zero new code; the day-1 baseline.
  - Keychain: a new **in-process** `Signer`. Signing itself is trivial pure-Go
    (schnorr + NIP-44 with the key in memory). The platform-specific part is
    *reading* the nsec from macOS Keychain / Windows Credential Manager / Linux
    Secret Service, and keychain libraries often pull CGO (fine on desktop; does
    not affect the Android build). Keychain is the "self-contained" option and the
    only one where the app holds the key (a shift from hanami's keyless model).
- **Android = keyless only: NIP-46 bunker + NIP-55 / Amber.**
  - Bunker: same existing code, as a fallback.
  - NIP-55: a new `Signer` backend that is essentially a clone of the `browsersign`
    enqueue/result mechanics on the Go side, plus a small Kotlin-to-Amber intent
    bridge. Keyless, native, offline-capable. Needs Amber (or another NIP-55 signer)
    installed; the bunker covers users without one.
  - No keychain / embedded-key option on Android (keyless is the decision).

Net: the bunker works on both platforms today; there are only two genuinely new
backends (desktop keychain, Android NIP-55), both small, both plugging into the same
four-method interface with no changes to any publish / upload / private-file path.

## Reachability nuance

A device running the built-in Blossom server is loopback-only for its own UI and
replicates **out** to your servers/peers (works today). The device as a **public
endpoint** (others pulling directly from it) is the same NAT problem the peer
federation + FIPS mesh already address.

## Sequencing

Not on the roadmap yet. If pursued: **desktop first** (Wails), since it's the least
work and validates the embedded-server + webview + signer pattern end to end; then
**Android**, which reuses the identical Go core and signer approach and adds the
Kotlin shell + foreground service. Going public (0.9.0) would naturally precede
shipping apps.
