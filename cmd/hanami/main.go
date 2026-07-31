// Command hanami runs a self-hosted Blossom server for a trusted group of
// npubs, with a server-rendered UI: sign in with a bunker (or npub), browse your
// blobs across every server you declare, and operate the built-in store. The
// Blossom surface is khatru/blossom, the same module haven runs in production,
// backed by hanami's content-addressed store. "A Blossom server with a UI on
// top", mirroring torii's "a relay with a UI on top".
package main

import (
	"context"
	"flag"
	"log"
	"net"
	"net/http"
	_ "net/http/pprof" // localhost-only debug server below (goroutine dumps); not on the app mux
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/nbd-wtf/go-nostr"

	"hanami/internal/blobstore"
	"hanami/internal/blossom"
	"hanami/internal/config"
	"hanami/internal/dashboard"
	"hanami/internal/discovery"
	"hanami/internal/netguard"
	"hanami/internal/server"
	"hanami/internal/session"
	"hanami/internal/signer"
)

// clientMetadata is what a user's NIP-46 signer shows when it labels this
// connection; see signer.ClientMetadata. The image is served by THIS instance,
// never the NIP-11 CDN default: that default exists so relay-directory crawlers
// don't load the operator's server, but this URL is fetched by exactly one party,
// the user's own signer, so pointing it at a CDN would put that device's IP in a
// third party's log every time it draws an approval prompt. On a loopback or
// LAN-only instance it simply isn't reachable and the signer shows no image,
// which is the right failure.
func clientMetadata(cfg *config.Config) signer.ClientMetadata {
	meta := signer.ClientMetadata{Name: "Hanami"}
	base := strings.TrimRight(cfg.ServiceURL, "/")
	// service_url defaults to "http://" + listen_addr, which can be hostless
	// ("http://:8787"). Send no URL at all rather than a broken one.
	if u, err := url.Parse(base); err == nil && u.Hostname() != "" {
		meta.URL = base
		meta.Image = base + "/icon"
	}
	return meta
}

// healthProbe hits the local HTTP port and reports 0 (up) or 1 (down), used by
// the container HEALTHCHECK so no curl/wget is needed in the image.
func healthProbe(listenAddr string) int {
	_, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		port = "8787"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/")
	if err != nil {
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode >= 500 {
		return 1
	}
	return 0
}

func main() {
	configPath := flag.String("config", "config.toml", "path to the config file")
	health := flag.Bool("health", false, "probe the HTTP port and exit 0/1 (container healthcheck)")
	pprofDebug := flag.Bool("pprof", false, "expose the net/http/pprof debug server on 127.0.0.1:6060 (heap/goroutine dumps can contain in-memory secrets; never enable on a shared/multi-tenant host)")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	if *health {
		os.Exit(healthProbe(cfg.ListenAddr))
	}
	if cfg.MemberCount() == 0 {
		log.Printf("WARNING: no members configured, every upload will be rejected. "+
			"Add your npub to %s.", *configPath)
	}
	for _, warn := range cfg.SecurityWarnings() {
		log.Printf("WARNING: %s", warn)
	}
	// Outbound SSRF policy for member-supplied server URLs. Relaxed by default
	// (loopback/LAN/Tailscale reachable, for a self-hoster); a public instance sets
	// restrict_servers_to_public to deny those ranges.
	blossom.SetServerPolicy(!cfg.RestrictServersToPublic)
	// go-nostr's websocket pool has no dial-time SSRF guard, so on a public instance
	// screen user-declared (kind:10002) relay URLs the same public-only way. A
	// self-hoster leaves this unset: local relays are legitimate and no per-lookup
	// DNS cost is paid.
	if cfg.RestrictServersToPublic {
		discovery.SetRelayScreen(func(u string) bool { return netguard.ScreenURL(u, false) == nil })
	}
	// Bootstrap relays for NIP-65 discovery: an operator points these at relays their
	// host can actually reach that hold their relay list, so discovery doesn't depend on
	// the hardcoded defaults being alive/reachable from this box. Empty keeps the default.
	discovery.SetBootstrapRelays(cfg.BootstrapRelays)

	store, err := blobstore.Open(cfg.DataDir)
	if err != nil {
		log.Fatalf("blobstore: %v", err)
	}

	// One-shot: backfill a sniffed content-type onto any stored blob that lacks
	// one (an early durability repair could store a copy without a MIME, which
	// then classified as "Other" with no preview). Off the hot path; safe to fail.
	go func() {
		if n, err := store.BackfillTypes(); err != nil {
			log.Printf("type backfill failed: %v", err)
		} else if n > 0 {
			log.Printf("type backfill: detected a content-type for %d stored blob(s)", n)
		}
	}()

	// Session discovery: resolve a signed-in user's Blossom servers + relays over
	// their NIP-65 relays (networked). One shared pool for all lookups.
	pool := nostr.NewSimplePool(context.Background())
	sessions := session.NewManager(func(ctx context.Context, pubkey string) ([]string, []string) {
		// Hard cap on total discovery so an all-relays-unreachable sign-in still
		// completes (degrading to the local store) rather than hanging.
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		res := discovery.ResolveServers(ctx, pool, pubkey)
		return res.Servers, res.Relays
	}).WithPersistence(session.NewFileStore(filepath.Join(cfg.DataDir, "session.json"))).
		// Membership is re-verified whenever a PERSISTED session is (re)installed (restart
		// restore, pending bunker retry), so removing a member also voids their on-disk
		// session, not just their live one. Reads current config state, so runtime
		// removals count.
		WithMemberCheck(cfg.IsMember).
		// What a user's NIP-46 signer shows when it labels this connection; see
		// signer.ClientMetadata. The image is served by THIS instance, never the
		// NIP-11 CDN default: that default exists so relay-directory crawlers don't
		// load the operator's server, but this URL is fetched by exactly one party,
		// the user's own signer, so pointing it at a CDN would put that device's IP
		// in a third party's log every time it draws an approval prompt. On a
		// loopback or LAN-only instance it simply isn't reachable, and the signer
		// shows no image, which is the right failure.
		WithClientMetadata(clientMetadata(cfg))

	relay, _ := server.New(cfg, store)
	dash := dashboard.New(cfg, store, sessions, pool)
	handler := dashboard.Wrap(relay, dash)

	// Restore a persisted sign-in so a restart skips the sign-in page. Kicked off
	// AFTER dashboard.New, which installs the browser-signer factory
	// (WithBrowserSigner): otherwise a restored NIP-07 session rebuilds with a nil
	// signer and is mislabeled as bunker (and can't sign). A bunker session
	// reconnects without re-approval; failures clear the stale state. Bounded
	// context so an unreachable bunker/relay at startup never wedges boot; the
	// server comes up immediately and sessions light up when restore lands.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := sessions.Restore(ctx, pool); err != nil {
			log.Printf("session restore failed (signed out): %v", err)
		} else if n := len(sessions.Sessions()); n > 0 {
			log.Printf("restored %d session(s)", n)
		}
	}()
	// Root context cancelled on SIGINT/SIGTERM: the background loops stop, then the HTTP
	// server drains and every database is Closed (which checkpoints its WAL). Without this
	// the process was killed with a dirty WAL, so a naive "copy the .db files" backup
	// silently restored EMPTY databases (all committed state sits in the -wal sidecars).
	rootCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Always launch the scrub loop: the interval is runtime-adjustable (Settings),
	// so it must be running even when currently disabled, to be woken on enable.
	go dash.RunBackgroundScrub(rootCtx)
	if iv := dash.ScrubIntervalMin(); iv > 0 {
		log.Printf("durability: background scrub every %d min (target %d copies)", iv, dash.RedundancyTarget())
	} else {
		log.Printf("durability: background scrub disabled (enable in Settings; target %d copies)", dash.RedundancyTarget())
	}
	// Background peer backup: signs with the node key, so it runs even with no one
	// signed in. A no-op until at least one peer is configured.
	go dash.RunPeerReplication(rootCtx)
	if n := len(cfg.PeerStore().List()); n > 0 {
		log.Printf("peer-backup: replicating local blobs to %d peer(s) as %s", n, cfg.InstanceNpub())
	}

	// Opt-in debug server for goroutine/heap dumps (curl 127.0.0.1:6060/debug/pprof/
	// goroutine?debug=2). Off by default: even bound to loopback, a heap/goroutine dump
	// can expose in-memory secrets (NIP-46 client key, the plaintext drive key, a
	// session passphrase key, bunker RPC plaintext) to any co-tenant local process, so
	// only start it when explicitly requested with -pprof.
	if *pprofDebug {
		log.Println("pprof debug server ENABLED on 127.0.0.1:6060 (do not use on a shared host)")
		go func() { log.Println("pprof debug:", http.ListenAndServe("127.0.0.1:6060", nil)) }()
	}

	log.Printf("hanami → http://%s  (dashboard + blossom · members: %d, public reads: %v)",
		cfg.ListenAddr, cfg.MemberCount(), cfg.AllowPublicReads)
	// ReadHeaderTimeout kills header slowloris; IdleTimeout reaps idle keep-alives.
	// ReadTimeout/WriteTimeout bound the whole request (slow body / slow response read)
	// to request_timeout_sec, a finite backstop against a client dribbling bytes when no
	// reverse proxy bounds it; it's generous (30 min default) because a max-size transfer
	// on a slow link is legitimate and no handler streams a long-lived response. The
	// required reverse proxy should still set a tighter connection-level bound.
	// MaxHeaderBytes bounds pre-auth CPU. Go's 1 MB default lets an unauthenticated
	// client send a BUD-11 token stuffed with tags that costs ~19 ms to parse and
	// signature-verify BEFORE any membership check can reject it, which is a cheap
	// way to eat a core. 32 KB is far above any legitimate request here (the largest
	// is an auth token with many "x" tags, low single-digit KB) and in line with what
	// nginx and Caddy allow.
	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
	if cfg.RequestTimeoutSec > 0 {
		srv.ReadTimeout = time.Duration(cfg.RequestTimeoutSec) * time.Second
		srv.WriteTimeout = time.Duration(cfg.RequestTimeoutSec) * time.Second
	}
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	<-rootCtx.Done()
	stop() // restore default signal handling, so a second SIGTERM force-kills a wedged drain
	log.Println("shutting down: draining requests and checkpointing databases…")
	shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		log.Printf("http shutdown: %v", err)
	}
	// Close the stores AFTER in-flight requests have drained: each Close checkpoints its
	// WAL, leaving a self-contained .db that a cold backup can copy safely.
	if err := dash.Close(); err != nil {
		log.Printf("close dashboard stores: %v", err)
	}
	if err := store.Close(); err != nil {
		log.Printf("close blob index: %v", err)
	}
	if err := cfg.Close(); err != nil {
		log.Printf("close members store: %v", err)
	}
	log.Println("shutdown complete")
}
