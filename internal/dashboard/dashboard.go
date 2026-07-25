// Package dashboard is hanami's server-rendered UI: a sign-in flow, a
// cross-server library (your blobs across every server you declare, with the
// built-in store folded in in-process), and an operator view of the local
// store. Rendered in Go the way torii's dashboard is, reading state directly
// rather than over the wire, and wearing the shared sumi-e identity. Ships
// helm.js for hypermedia.
package dashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "embed"

	"github.com/nbd-wtf/go-nostr"
	"github.com/nbd-wtf/go-nostr/nip19"

	"hanami/internal/appdata"
	"hanami/internal/blobstore"
	"hanami/internal/blossom"
	"hanami/internal/browsersign"
	"hanami/internal/config"
	"hanami/internal/drive"
	"hanami/internal/eventvault"
	"hanami/internal/folders"
	"hanami/internal/library"
	"hanami/internal/peers"
	"hanami/internal/privatelist"
	"hanami/internal/session"
	"hanami/internal/shares"
)

//go:embed assets/helm.js
var helmJS []byte

//go:embed assets/hext.js
var hextJS []byte

//go:embed assets/enhance.js
var enhanceJS []byte

//go:embed assets/signer.js
var signerJS []byte

//go:embed assets/vidthumb.js
var vidthumbJS []byte

// hanami branding, embedded so the sign-in card serves its banner (and /icon) from its own
// origin: no external image host to depend on, no fetch-under-lock, works offline and under
// the sign-in page's strict img-src 'self' CSP. The public NIP-11 directory doc points at a
// CDN instead (see serveRelayInfo), to keep relay-crawler traffic off the instance.
//
//go:embed assets/icon.png
var defaultIcon []byte

//go:embed assets/banner.jpg
var defaultBanner []byte

// Hydrator fetches a user's folders and private library from their relays.
// Injectable so the library view can be rendered offline in tests.
type Hydrator func(ctx context.Context, relays []string, pubkey string, decrypt privatelist.DecryptFunc, passKey []byte) ([]folders.Folder, privatelist.PrivateList)

// cacheTTL bounds how long a user's fetched folders/private list is reused
// before a fresh networked fetch. Short enough to feel live, long enough that
// browsing doesn't re-hit relays on every page.
const cacheTTL = 30 * time.Second

// renderTimeout caps how long a FIRST-ever view render waits for its background
// hydrate before giving up and painting empty. go-nostr's pool query does NOT
// honor ctx cancellation for a stalled relay (its wg.Wait blocks until the relay's
// goroutine exits, which a silent-but-connected relay never does), so a ctx
// deadline can't bound it; the hydrate runs in the background and this only bounds
// the wait. Healthy relays finish in ~1-2s.
const renderTimeout = 8 * time.Second

// hydrateTimeout is the background hydrate's own ceiling. The pool query may still
// overrun it (see above), but it bounds everything else and lets the goroutine be
// reclaimed rather than living forever.
const hydrateTimeout = 60 * time.Second

// publishTimeout bounds a mutation's relay publish. publish returns as soon as the
// first relay accepts and drains the rest on a detached context with this ceiling, so
// a slow or silent relay can't gate the response yet the event still reaches everyone.
const publishTimeout = 10 * time.Second

// hydrateView is a completed hydration's user-facing result.
type hydrateView struct {
	folders []folders.Folder
	priv    privatelist.PrivateList
	lib     library.Library
}

// hydrateCall is one in-flight background hydrate; done closes when res is set.
type hydrateCall struct {
	done chan struct{}
	res  hydrateView
}

type hydrateEntry struct {
	folders      []folders.Folder
	priv         privatelist.PrivateList
	lib          library.Library
	pubMeta      map[string]privatelist.FileMeta // sha -> public metadata, from the drive tree
	unindexed    []library.Item                  // /list blobs with no drive node (drive-active only); shown in the Unindexed view
	serverCounts map[string]int                  // server URL(trimmed) -> overlay-corrected blob count
	kindCounts   map[string]int                  // display-kind -> whole-library count (lazily memoized; nil until first render)
	nameBySha    map[string]string               // sha -> display name (lazily memoized from folders+pubMeta; nil until first render)
	typeBySha    map[string]string               // sha -> drive-node MIME fallback (lazily memoized from pubMeta; nil until first render)
	localCount   int                             // built-in store blob count (whole store), so the sidebar needn't full-scan blobs per render
	localBytes   int64                           // built-in store total bytes (whole store)
	at           time.Time
	passKeyLen   int // invalidate when a passphrase unlock changes the key
}

// Dashboard renders the UI over the config, store, and session manager.
type Dashboard struct {
	cfg                  *config.Config
	store                *blobstore.Store
	sessions             *session.Manager
	pool                 *nostr.SimplePool
	ingest               *ingestLimiter // caps concurrent in-flight blob INGESTIONS/uploads (bounds memory)
	readFetch            *ingestLimiter // caps concurrent blob READ-fetches (thumb/view/private/mirror), kept SEPARATE from ingest so a slow remote read can't starve uploads
	nonces               *nonceStore    // single-use nonces for the sign-in + share-grant challenges (anti-replay)
	signInThrottle       *ipThrottle    // per-IP rate limit on the unauthenticated sign-in endpoints (/connect, /nip07*)
	hydrate              Hydrator
	driveTreeFn          func(pubkey string) (*drive.Tree, bool) // test seam: overrides loadDriveTree
	signIn               *template.Template
	library              *template.Template
	settings             *template.Template
	transferModal        *template.Template
	viewModal            *template.Template
	renameModal          *template.Template
	moveModal            *template.Template
	moveFolderModal      *template.Template
	mergeFolderModal     *template.Template
	renameFolderModal    *template.Template
	customizeFolderModal *template.Template
	uploadModal          *template.Template
	newFolder            *template.Template
	durabilityModal      *template.Template
	migrateModal         *template.Template
	bulkCopy             *template.Template
	bulkMove             *template.Template
	bulkDownload         *template.Template
	shareDialog          *template.Template
	shareCreated         *template.Template
	help                 *template.Template
	shareView            *template.Template
	shareFolderView      *template.Template
	shareGone            *template.Template
	shareAuth            *template.Template

	mu                sync.Mutex
	cache             map[string]hydrateEntry // pubkey -> folders/private
	driveKeys         map[string][32]byte     // pubkey -> unlocked drive key (in-memory only; one signer decrypt per session)
	restoreDone       map[string]bool         // pubkey -> a peer vault-restore reached a definitive outcome (restored, or all backup peers confirmed empty)
	restoreInflight   map[string]bool         // pubkey -> a restore attempt is running (single-flight)
	restoreAt         map[string]time.Time    // pubkey -> last restore attempt, to throttle retries while peers are down
	reconcileInflight map[string]bool         // "<pubkey>|nodes" / "<pubkey>|appdata" -> a background relay reconcile is running (single-flight), so vault-first renders don't each spawn a relay sweep
	quotaMu           sync.Mutex              // guards reservedBytes
	reservedBytes     map[string]int64        // pubkey -> bytes reserved by in-flight uploads, so concurrent uploads see each other's usage and can't each pass a stale committed-only quota check (bounded TOCTOU)
	icon              imageAsset              // this instance's icon bytes (operator override or built-in), served from /icon
	banner            imageAsset              // this instance's banner bytes (operator override or built-in), served from /banner
	reseedMu          sync.Mutex              // guards reseededAt
	reseededAt        map[string]time.Time    // "pubkey|kind:dtag" -> next time a relay reseed of this event is ELIGIBLE (short retry window on failure, full cooldown once a relay accepted)
	driveKeyGen       sync.Mutex              // serializes drive-key create-on-first-use so two writers can't mint divergent keys

	hydrateMu       sync.Mutex                        // guards hydrateInflight
	hydrateInflight map[string]*hydrateCall           // pubkey -> in-flight background hydrate (single-flight)
	deletedFolders  map[string]bool                   // folder address -> deleted this session (NIP-09 suppression)
	pendingNodes    map[string]map[string]pendingNode // pubkey -> node id -> recent local drive write (create/edit/tombstone), overlaid on the relay fetch so writes show instantly and survive propagation lag; TTL-aged
	driveNodes      map[string]driveNodesEntry        // pubkey -> cached decrypted drive nodes, so a mutation resolves its target and a render assembles the tree without re-fetching every node; dropped on any publish (invalidateCacheFor)
	// NIP-78 app-data (kind:30078), one generic cache per namespace, all hydrated in
	// one relay round-trip (hydrateAppDataAsync) and written cold-safely (see appdataCache).
	appdataCaches    []appdataHydratable
	appdataFetching  map[string]bool                                                                                         // pubkey -> a single-flight all-namespace hydrate is in flight
	appdataGen       map[string]uint64                                                                                       // pubkey -> logout generation; bumped on forget so a stale in-flight goroutine can't repopulate the cache
	appdataMu        sync.Mutex                                                                                              // guards appdataFetching + appdataGen
	appdataFetch     func(ctx context.Context, relays []string, pubkey string, namespaces ...string) map[string]*nostr.Event // test seam for fetchAppData; nil in production
	prefsCache       *appdataCache[uiPrefs]
	pinsCache        *appdataCache[[]pinRef]
	migratedCache    *appdataCache[migratedDoc]
	serverNamesCache *appdataCache[map[string]string]

	scrubMu    sync.Mutex
	scrubByPK  map[string]*scrubRun // per-member durability scrub (a member sees only their own)
	repairSeen map[string]bool      // shas queued for repair-on-read (dedup); size-capped, see repairOnRead
	repairSem  chan struct{}        // bounds concurrent repair-on-read HEAD-probe storms (a burst of first-views)

	drivePubMu    sync.Mutex           // guards drivePubQueue
	drivePubQueue map[string]drivePush // key -> latest signed version of a node awaiting relay push (coalesced; see publish.go)
	drivePubOrder chan string          // FIFO of queued keys, drained by drivePublishConcurrency workers; bounds distinct pending nodes

	profileMu sync.Mutex
	profiles  map[string]profEntry // pubkey -> cached kind:0 profile (header chip)
	profFetch map[string]bool      // single-flight guard for profile fetches

	verified *verifiedPlacement // HEAD-verified placement overlay for /list counts

	peerStatMu  sync.Mutex            // guards peerStat + peerStatVer
	peerStat    map[string]peerBackup // peer URL -> last-known backup status (from the replication driver)
	peerStatVer int                   // bumped on every status change, for the cheap /peers-poll change-check
	peerWake    chan struct{}         // nudge the replication driver to run a pass now (buffered, coalescing)

	legacyCache map[string]legacyCacheEntry // pubkey -> last-decrypted legacy Bloom list + event (for edits)

	migrateMu sync.Mutex               // guards migrateByPK
	migrateBy map[string]migrateStatus // per-member Bloom → drive migration progress

	redTarget atomic.Int64  // runtime redundancy target (settings-adjustable; persisted)
	scrubMin  atomic.Int64  // runtime background-scrub interval in minutes (0 = off; persisted)
	scrubWake chan struct{} // pokes RunBackgroundScrub to re-read scrubMin after a settings change
	shareOn   atomic.Bool   // master switch: are share links enabled (owner setting; persisted)

	signHub       *browsersign.Hub  // bridges NIP-07 browser signing to the Signer interface
	shares        *shares.Store     // persisted share links (server-mediated, expiring/revocable)
	vault         *eventvault.Store // durable local copy of drive-critical events (DK + nodes), healed on read, re-seeded to relays + peers
	vaultDegraded bool              // the on-disk vault failed to open and we fell back to in-memory: durability is OFF until fixed

	shareGrantMu sync.Mutex            // guards shareGrants
	shareGrants  map[string]shareGrant // ephemeral recipient auth for npub-gated shares (not member sessions)
}

// New builds a Dashboard. pool may be nil (folders/private fetch degrade to
// empty), which is convenient for tests.
func New(cfg *config.Config, store *blobstore.Store, sessions *session.Manager, pool *nostr.SimplePool) *Dashboard {
	d := &Dashboard{
		cfg:                  cfg,
		store:                store,
		sessions:             sessions,
		pool:                 pool,
		nonces:               newNonceStore(),
		signInThrottle:       newIPThrottle(10, time.Minute),
		ingest:               newIngestLimiter(cfg.MaxConcurrentUploads),
		readFetch:            newIngestLimiter(cfg.MaxConcurrentUploads),
		signIn:               template.Must(template.New("signin").Parse(signInHTML)),
		library:              template.Must(template.New("library").Funcs(iconFuncs).Parse(libraryHTML + duraMeterDefine + sharesPaneDefine + signerBannerDefine)),
		settings:             template.Must(template.New("settings").Funcs(iconFuncs).Funcs(settingsFuncs).Parse(settingsHTML)),
		transferModal:        template.Must(template.New("transfer").Parse(transferModalHTML)),
		viewModal:            template.Must(template.New("view").Parse(viewModalHTML)),
		renameModal:          template.Must(template.New("rename").Parse(renameModalHTML)),
		moveModal:            template.Must(template.New("move").Parse(moveModalHTML)),
		moveFolderModal:      template.Must(template.New("movefolder").Parse(moveFolderModalHTML)),
		mergeFolderModal:     template.Must(template.New("mergefolder").Parse(mergeFolderModalHTML)),
		renameFolderModal:    template.Must(template.New("renamefolder").Parse(renameFolderModalHTML)),
		customizeFolderModal: template.Must(template.New("customizefolder").Parse(customizeFolderModalHTML)),
		uploadModal:          template.Must(template.New("upload").Funcs(iconFuncs).Parse(uploadModalHTML)),
		newFolder:            template.Must(template.New("newfolder").Parse(newFolderModalHTML)),
		durabilityModal:      template.Must(template.New("durability").Parse(durabilityModalHTML + duraMeterDefine)),
		migrateModal:         template.Must(template.New("migrate").Parse(migrateModalHTML)),
		bulkCopy:             template.Must(template.New("bulkcopy").Parse(bulkCopyModalHTML)),
		bulkMove:             template.Must(template.New("bulkmove").Parse(bulkMoveModalHTML)),
		bulkDownload:         template.Must(template.New("bulkdl").Parse(bulkDownloadModalHTML)),
		shareDialog:          template.Must(template.New("sharedlg").Parse(shareDialogHTML)),
		shareCreated:         template.Must(template.New("sharemade").Parse(shareCreatedHTML)),
		help:                 template.Must(template.New("help").Funcs(iconFuncs).Parse(helpHTML)),
		shareView:            template.Must(template.New("shareview").Parse(shareViewHTML)),
		shareFolderView:      template.Must(template.New("sharefolderview").Parse(shareFolderViewHTML)),
		shareGone:            template.Must(template.New("sharegone").Parse(shareGoneHTML)),
		shareAuth:            template.Must(template.New("shareauth").Parse(shareAuthHTML)),
		cache:                map[string]hydrateEntry{},
		driveKeys:            map[string][32]byte{},
		restoreDone:          map[string]bool{},
		restoreInflight:      map[string]bool{},
		reconcileInflight:    map[string]bool{},
		reservedBytes:        map[string]int64{},
		restoreAt:            map[string]time.Time{},
		reseededAt:           map[string]time.Time{},
		hydrateInflight:      map[string]*hydrateCall{},
		deletedFolders:       map[string]bool{},
		pendingNodes:         map[string]map[string]pendingNode{},
		driveNodes:           map[string]driveNodesEntry{},
		appdataFetching:      map[string]bool{},
		appdataGen:           map[string]uint64{},
		repairSeen:           map[string]bool{},
		repairSem:            make(chan struct{}, repairConcurrency),
		drivePubQueue:        map[string]drivePush{},
		drivePubOrder:        make(chan string, drivePubDepth),
		scrubByPK:            map[string]*scrubRun{},
		migrateBy:            map[string]migrateStatus{},
		profiles:             map[string]profEntry{},
		profFetch:            map[string]bool{},
		verified:             newVerifiedPlacement(normalizeServer(cfg.ServiceURL)),
		legacyCache:          map[string]legacyCacheEntry{},
		scrubWake:            make(chan struct{}, 1),
		peerStat:             map[string]peerBackup{},
		peerWake:             make(chan struct{}, 1),
		shareGrants:          map[string]shareGrant{},
	}
	d.hydrate = d.poolHydrate
	// Background workers draining the coalescing drive-publish queue (see publish.go).
	for i := 0; i < drivePublishConcurrency; i++ {
		go d.drivePubWorker()
	}
	d.redTarget.Store(int64(cfg.RedundancyTarget))
	d.scrubMin.Store(int64(cfg.ScrubIntervalMin))
	d.shareOn.Store(true)   // sharing on by default; a persisted override can disable it
	d.loadDurabilityPrefs() // saved overrides win over the config defaults
	d.loadInstancePrefs()   // public-read + sharing overrides (persisted)
	d.loadProfiles()        // last-good avatars/names, so the header survives a restart or a flaky kind:0 fetch
	// The sign-in card banner (and /icon, for operators who self-host NIP-11) is served from
	// our own origin as embedded bytes, so there's no external image host to depend on and no
	// fetch-under-lock in the request path.
	d.icon = embeddedAsset(defaultIcon)
	d.banner = embeddedAsset(defaultBanner)
	// A configured data dir gets a persisted share DB; an empty one (degenerate
	// configs, tests) uses an in-memory store so nothing is written to the cwd.
	if cfg.DataDir == "" {
		d.shares, _ = shares.Open(":memory:")
	} else if sh, err := shares.Open(filepath.Join(cfg.DataDir, "shares.db")); err == nil {
		d.shares = sh
	} else {
		log.Printf("shares: %v (using an in-memory share store)", err)
		d.shares, _ = shares.Open(":memory:")
	}
	d.shares.Prune(time.Now()) // drop revoked/expired rows left from earlier runs
	// The durable drive-event vault (DK + drive nodes), so a relay loss can't take
	// the drive index or private-file keys with it. In-memory when there's no data
	// dir (tests), so nothing lands in the cwd.
	if cfg.DataDir == "" {
		d.vault, _ = eventvault.Open(":memory:")
	} else {
		// OpenResilient sidelines a corrupt/unreadable vault and rebuilds a fresh one
		// (relays + peers reseed it), so a bad file self-heals instead of degrading every
		// restart to in-memory. Only if the rebuild ALSO fails (e.g. an unwritable data
		// dir) do we fall back to in-memory and flag the durability loss loudly, in the
		// log and in Settings, since a silent downgrade is how the drive index/keys
		// quietly stop being backed up.
		vaultPath := filepath.Join(cfg.DataDir, "eventvault.db")
		v, rebuilt, err := eventvault.OpenResilient(vaultPath)
		switch {
		case err != nil:
			log.Printf("eventvault: DURABILITY DEGRADED: could not open or rebuild %s: %v", vaultPath, err)
			log.Printf("eventvault: running with an in-memory vault, the drive index and private-file keys are NOT being backed up locally; fix the data dir and restart")
			d.vaultDegraded = true
			d.vault, _ = eventvault.Open(":memory:")
		case rebuilt:
			log.Printf("eventvault: %s was unreadable; sidelined it and rebuilt a fresh durable vault (relays and peers will reseed it)", vaultPath)
			d.vault = v
		default:
			d.vault = v
		}
	}
	// NIP-07 sign-in gets a browser-bridge signer so the daemon can request
	// signatures/NIP-44 from the extension, full parity with a bunker.
	d.signHub = browsersign.NewHub()
	sessions.WithBrowserSigner(func(pk string) session.SignerAny { return d.signHub.NewSigner(pk) })
	d.initAppdataCaches()
	return d
}

// Close releases the Dashboard's durable stores (the eventvault and the share DB),
// checkpointing their WAL on close so a cleanly-stopped data_dir has self-contained .db
// files that a cold backup can copy safely. Called by the daemon's shutdown handler.
func (d *Dashboard) Close() error {
	var firstErr error
	if d.vault != nil {
		if err := d.vault.Close(); err != nil {
			firstErr = err
		}
	}
	if d.shares != nil {
		if err := d.shares.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// initAppdataCaches registers the NIP-78 namespace caches (each appends itself to
// d.appdataCaches so hydrateAppDataAsync covers them all in one round-trip).
func (d *Dashboard) initAppdataCaches() {
	d.prefsCache = newAppdataCache(d, appdata.NSPrefs,
		defaultPrefs,
		func(ev *nostr.Event, dec appdata.DecryptFunc) (uiPrefs, bool) {
			var p uiPrefs
			if appdata.Parse(ev, dec, &p) != nil {
				return uiPrefs{}, false
			}
			return p, true
		},
		func(p uiPrefs) any { return p },
		func(r *http.Request) (uiPrefs, bool) { return readPrefs(r), true },
		writePrefs,
	)
	d.pinsCache = newAppdataCache(d, appdata.NSPins,
		func() []pinRef { return nil },
		func(ev *nostr.Event, dec appdata.DecryptFunc) ([]pinRef, bool) {
			var doc pinsDoc
			if appdata.Parse(ev, dec, &doc) != nil {
				return nil, false
			}
			return doc.Items, true
		},
		func(p []pinRef) any { return pinsDoc{Items: p} },
		func(r *http.Request) ([]pinRef, bool) { return readPinsCookie(r), true },
		writePinsCookie,
	)
	d.migratedCache = newAppdataCache(d, appdata.NSMigrated,
		func() migratedDoc { return migratedDoc{} },
		func(ev *nostr.Event, dec appdata.DecryptFunc) (migratedDoc, bool) {
			var m migratedDoc
			if appdata.Parse(ev, dec, &m) != nil || m.CompletedAt == 0 {
				return migratedDoc{}, false
			}
			return m, true
		},
		func(m migratedDoc) any { return m },
		nil, nil, // no local cookie: the marker is Nostr-only
	)
	d.serverNamesCache = newAppdataCache(d, appdata.NSServerNames,
		func() map[string]string { return map[string]string{} },
		func(ev *nostr.Event, dec appdata.DecryptFunc) (map[string]string, bool) {
			out := map[string]string{}
			if appdata.Parse(ev, dec, &out) != nil {
				return map[string]string{}, false
			}
			return out, true
		},
		func(m map[string]string) any { return m },
		func(r *http.Request) (map[string]string, bool) { return readServerNamesCookie(r), true },
		writeServerNamesCookie,
	)
}

// cachedView returns the user's folders, private list, and cross-server blob
// library, fetching over relays/servers only when the cache is stale or the
// passphrase key changed. Caching matters especially with a bunker: each remote
// /list needs a NIP-46-signed token, so re-listing every render would be slow.
// Wraps the (injectable) hydrate so tests exercise the cache too.
func (d *Dashboard) cachedView(_ context.Context, sess *session.Session) ([]folders.Folder, privatelist.PrivateList, library.Library) {
	d.mu.Lock()
	c, have := d.cache[sess.Pubkey]
	usable := have && c.passKeyLen == len(sess.PassKey) // a wrong-passkey cache must not be served stale
	fresh := usable && time.Since(c.at) < cacheTTL
	d.mu.Unlock()
	if fresh {
		return c.folders, c.priv, c.lib
	}

	// Stale-while-revalidate. A synchronous hydrate can block ~2 min on a stalled
	// relay (go-nostr's pool query ignores ctx cancellation), so we never wait on it
	// in the request: kick off (or join) a single background hydrate and serve the
	// last-good view instantly. Only a first-ever render (no prior view at all)
	// waits, briefly, for a first paint, else it renders empty and fills in on the
	// next load once the background hydrate has cached a result.
	call, started := d.startHydrate(sess)
	if usable {
		return c.folders, c.priv, c.lib // stale but same key: serve instantly, refresh behind it
	}
	if !started {
		return nil, privatelist.PrivateList{}, library.Library{} // another render is already hydrating
	}
	select {
	case <-call.done:
		return call.res.folders, call.res.priv, call.res.lib
	case <-time.After(renderTimeout):
		return nil, privatelist.PrivateList{}, library.Library{}
	}
}

// viewWarm reports whether a usable hydrated view is cached for this session (a
// completed signer-ready hydrate under the current passkey). The reconnect poll uses it
// to hold the redirect until the view is actually ready to paint, so the reloaded page
// shows the drive instead of an empty grid it then has to hydrate (the "empty after
// reconnect" symptom).
func (d *Dashboard) viewWarm(sess *session.Session) bool {
	d.mu.Lock()
	c, have := d.cache[sess.Pubkey]
	warm := have && c.passKeyLen == len(sess.PassKey)
	d.mu.Unlock()
	return warm
}

// startHydrate returns the in-flight background hydrate for the session, starting
// one if none is running. The bool is true only for the caller that started it.
// Single-flight so concurrent renders (and the scrub) share one hydrate instead of
// each piling another stuck query onto a stalled relay.
func (d *Dashboard) startHydrate(sess *session.Session) (*hydrateCall, bool) {
	d.hydrateMu.Lock()
	if call, ok := d.hydrateInflight[sess.Pubkey]; ok {
		d.hydrateMu.Unlock()
		return call, false
	}
	call := &hydrateCall{done: make(chan struct{})}
	d.hydrateInflight[sess.Pubkey] = call
	d.hydrateMu.Unlock()

	go func() {
		call.res = d.doHydrate(sess)
		d.hydrateMu.Lock()
		delete(d.hydrateInflight, sess.Pubkey)
		d.hydrateMu.Unlock()
		close(call.done)
	}()
	return call, true
}

// doHydrate performs the networked hydration and caches it. It runs off the request
// goroutine (see cachedView), so it uses its own background context; the pool query
// may overrun it, which is fine; the caller has already returned.
func (d *Dashboard) doHydrate(sess *session.Session) hydrateView {
	ctx, cancel := context.WithTimeout(context.Background(), hydrateTimeout)
	defer cancel()

	// A NIP-07 (browser-signer) session can't sign during the very render that boots
	// the signing loop, so the /list tokens fail on first paint; capture that so we
	// don't cache the incomplete view.
	signerReady := d.signerReady(sess)
	lib := library.Load(ctx, d.store, d.libraryServers(sess), sess.Pubkey, sess.Signer)
	// The encrypted drive is the only storage model: the library is defined entirely by
	// the drive index (folders and private files from the drive tree via driveModel), and
	// /list is filtered to drive-known blobs, everything else is unindexed. Every operator
	// gets a drive; if none exists yet, auto-initialize an empty one so a fresh user starts
	// organizing and a Bloom user's blobs land in Unindexed until they import from Settings.
	var fs []folders.Folder
	var pl privatelist.PrivateList
	var pubMeta map[string]privatelist.FileMeta
	var unindexed []library.Item
	tree, ok := d.driveActive(ctx, sess)
	if !ok && signerReady && sess.CanUpload() {
		// ensureDriveKey respects the backup-peer guard, so a peered setup can't fork its
		// key; on failure we retry on the next hydrate.
		if _, err := d.ensureDriveKey(ctx, sess); err == nil {
			tree, ok = d.driveActive(ctx, sess)
		}
	}
	if ok {
		fs, pl, pubMeta = driveModel(tree) // pubMeta keys = the drive's public hashes
		public := make(map[string]bool, len(pubMeta))
		for h := range pubMeta {
			public[h] = true
		}
		lib, unindexed = keepDriveBlobs(lib, pl, public)
	} else {
		// No drive yet (signer still connecting, or the backup-peer guard hasn't cleared).
		// There is no legacy view: show every blob as unindexed until the drive comes up.
		unindexed = lib.Items
		lib.Items = nil
		lib.TotalBlobs = 0
	}
	serverCounts := d.computeServerCounts(sess.Pubkey, lib, pl)
	// Built-in store totals for the sidebar "This server" row. Computed here (once per
	// hydrate) rather than in serveLibrary, so a per-render count(*)+sum(size) full scan
	// of the whole blobs table doesn't run on every paint (and hold the single DB conn).
	localCount, localBytes := d.store.Stats()

	d.mu.Lock()
	if signerReady {
		d.cache[sess.Pubkey] = hydrateEntry{folders: fs, priv: pl, lib: lib, pubMeta: pubMeta, unindexed: unindexed, serverCounts: serverCounts, localCount: localCount, localBytes: localBytes, at: time.Now(), passKeyLen: len(sess.PassKey)}
	}
	// When the signer isn't ready the hydrate is incomplete (no /list tokens, the private
	// list still locked); don't cache it, but leave any prior good view in place, so a
	// reconnect reload serves the last-good drive instantly instead of a cold, possibly
	// empty paint (the "empty after reconnect, fixed by refresh" symptom).
	d.mu.Unlock()
	return hydrateView{folders: fs, priv: pl, lib: lib}
}

// signerReady reports whether the session can sign right now: always true for a
// bunker/local signer, and for a NIP-07 browser signer only while its poll loop
// is connected (so a first-paint render, before the loop is up, reads as false).
func (d *Dashboard) signerReady(sess *session.Session) bool {
	if !usesBrowserSigner(sess) {
		return true
	}
	// Connected, not Polling: the raw poller count is legitimately 0 between poll cycles and
	// while the browser is busy performing a job, and keying readiness on it made random
	// renders flash the reconnect banner / take the degraded drive path mid-session. Connected
	// applies the same recent-activity rule the hub itself uses to accept jobs.
	return d.signHub != nil && d.signHub.Connected(sess.Pubkey)
}

// publicMeta returns the cached public metadata map, warming the view cache
// first so callers that only need names don't have to thread it through
// cachedView's signature.
func (d *Dashboard) publicMeta(ctx context.Context, sess *session.Session) map[string]privatelist.FileMeta {
	d.cachedView(ctx, sess) // ensure the cache (and its pubMeta) is warm
	return d.pubMetaCached(sess.Pubkey)
}

// pubMetaCached returns the cached pubMeta WITHOUT warming the cache, for a caller that has
// already warmed the view this request (serveLibrary calls cachedView up front), so the
// per-render node-metadata lookup doesn't pay a second cachedView round-trip + lock.
func (d *Dashboard) pubMetaCached(pubkey string) map[string]privatelist.FileMeta {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c, ok := d.cache[pubkey]; ok {
		return c.pubMeta
	}
	return nil
}

// computeServerCounts tallies, per remote server, how many of the user's blobs it
// holds by HEAD-corrected placement (each blob once). Overlay-corrected so a
// server that under-reports /list still shows its true count. Computed once at
// cache-build (the overlay only moves on a scrub/repair, both of which invalidate
// the cache), not per render.
func (d *Dashboard) computeServerCounts(pubkey string, lib library.Library, priv privatelist.PrivateList) map[string]int {
	live := make(map[string]*library.Item, len(lib.Items))
	for i := range lib.Items {
		live[lib.Items[i].SHA256] = &lib.Items[i]
	}
	counts := map[string]int{}
	seen := map[string]bool{}
	tally := func(sha string, listServers []string) {
		if seen[sha] {
			return
		}
		seen[sha] = true
		for _, srv := range d.verified.correctedServers(pubkey, sha, listServers) {
			counts[trimSlash(srv)]++
		}
	}
	for i := range lib.Items {
		tally(lib.Items[i].SHA256, lib.Items[i].Servers)
	}
	for _, e := range priv.Entries {
		ls := e.Servers
		if lit := live[e.SHA256]; lit != nil {
			ls = lit.Servers
		}
		tally(e.SHA256, ls)
	}
	return counts
}

// serverCountsOf returns the cached per-server counts, warming the view cache.
func (d *Dashboard) serverCountsOf(ctx context.Context, sess *session.Session) map[string]int {
	d.cachedView(ctx, sess)
	d.mu.Lock()
	defer d.mu.Unlock()
	if c, ok := d.cache[sess.Pubkey]; ok {
		return c.serverCounts
	}
	return nil
}

// localStatsOf returns the built-in store's blob count + total bytes from the warm
// view cache (memoized in doHydrate). Falls back to a live scan only when no view is
// cached yet, so the sidebar "This server" row never triggers a per-render full-table
// count(*)+sum(size) on the hot path.
func (d *Dashboard) localStatsOf(ctx context.Context, sess *session.Session) (int, int64) {
	d.cachedView(ctx, sess)
	d.mu.Lock()
	if c, ok := d.cache[sess.Pubkey]; ok {
		d.mu.Unlock()
		return c.localCount, c.localBytes
	}
	d.mu.Unlock()
	return d.store.Stats()
}

// cachedKindCounts returns the memoized whole-library kinds tally for pk, or nil
// if this cache entry hasn't computed it yet (or there's no entry).
func (d *Dashboard) cachedKindCounts(pk string) map[string]int {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c, ok := d.cache[pk]; ok {
		return c.kindCounts
	}
	return nil
}

// storeKindCounts memoizes the kinds tally on pk's current cache entry, so later
// renders (until the next cachedView rebuild) skip the full-library scan.
func (d *Dashboard) storeKindCounts(pk string, kc map[string]int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c, ok := d.cache[pk]; ok {
		c.kindCounts = kc
		d.cache[pk] = c
	}
}

// cachedNameBySha / cachedTypeBySha return the memoized display-name and MIME-fallback
// maps for pk, or nil if this cache entry hasn't computed them yet (or there's no
// entry). Both are pure functions of the cached folders + pubMeta, so they only change
// when cachedView rebuilds; the returned maps are read-only (shared, never mutated).
func (d *Dashboard) cachedNameBySha(pk string) map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c, ok := d.cache[pk]; ok {
		return c.nameBySha
	}
	return nil
}

func (d *Dashboard) cachedTypeBySha(pk string) map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c, ok := d.cache[pk]; ok {
		return c.typeBySha
	}
	return nil
}

// storeNameBySha / storeTypeBySha memoize the maps on pk's current cache entry, so
// later renders skip rebuilding them from folders + pubMeta on every paint.
func (d *Dashboard) storeNameBySha(pk string, m map[string]string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c, ok := d.cache[pk]; ok {
		c.nameBySha = m
		d.cache[pk] = c
	}
}

func (d *Dashboard) storeTypeBySha(pk string, m map[string]string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c, ok := d.cache[pk]; ok {
		c.typeBySha = m
		d.cache[pk] = c
	}
}

// serverLabel is a server's display name if the user set one, else its hostname.
func serverLabel(names map[string]string, url string) string {
	if n := names[trimSlash(url)]; n != "" {
		return n
	}
	return hostOf(url)
}

// nameMap resolves display names: a file's own drive-node name (from publicMeta)
// wins over a folder-hint name.
func (d *Dashboard) nameMap(ctx context.Context, sess *session.Session, folderList []folders.Folder) map[string]string {
	if m := d.cachedNameBySha(sess.Pubkey); m != nil {
		return m
	}
	m := folders.BuildNameMap(folderList)
	for sha, meta := range d.publicMeta(ctx, sess) {
		if meta.Name != "" {
			m[sha] = meta.Name
		}
	}
	d.storeNameBySha(sess.Pubkey, m)
	return m
}

// typeMap resolves each sha's MIME from its drive-node metadata. It backs a
// display fallback: when the cross-server listing carries no content-type (a
// server that doesn't report one), the drive still knows what the file is, so it
// classifies correctly instead of "Other".
func (d *Dashboard) typeMap(ctx context.Context, sess *session.Session) map[string]string {
	if m := d.cachedTypeBySha(sess.Pubkey); m != nil {
		return m
	}
	m := map[string]string{}
	for sha, meta := range d.publicMeta(ctx, sess) {
		if meta.Type != "" {
			m[sha] = meta.Type
		}
	}
	d.storeTypeBySha(sess.Pubkey, m)
	return m
}

// effType returns t, or the metadata fallback when t is empty.
func effType(t, fallback string) string {
	if t != "" {
		return t
	}
	return fallback
}

// preferUploaded chooses the per-owner drive-node upload time over the shared blob
// row's, so a co-owner of the identical bytes can't shift another owner's displayed
// timestamp (or sort order) by re-uploading. Falls back to the shared value for a blob
// with no drive node (an unindexed blob has no per-owner metadata of its own).
func preferUploaded(node, shared int64) int64 {
	if node > 0 {
		return node
	}
	return shared
}

// WithHydrator overrides how folders/private are fetched (used in tests).
func (d *Dashboard) WithHydrator(h Hydrator) *Dashboard {
	d.hydrate = h
	return d
}

// WithDrive makes loadDriveTree (and thus the whole drive view + mutation resolution)
// return the given tree, so a test can exercise the drive-only pipeline from an in-memory
// tree without a relay/vault. Tests only.
func (d *Dashboard) WithDrive(tree *drive.Tree) *Dashboard {
	d.driveTreeFn = func(string) (*drive.Tree, bool) { return tree, tree != nil }
	return d
}

// poolHydrate is the real, networked hydrator: fetch folders + private list over
// the user's relays, bounded so a slow relay can't stall the render.
func (d *Dashboard) poolHydrate(ctx context.Context, relays []string, pubkey string, decrypt privatelist.DecryptFunc, passKey []byte) ([]folders.Folder, privatelist.PrivateList) {
	if d.pool == nil || len(relays) == 0 {
		return nil, privatelist.PrivateList{}
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	fs := d.filterDeleted(pubkey, folders.Fetch(ctx, d.pool, relays, pubkey))
	return fs, d.loadPrivate(ctx, relays, pubkey, decrypt, passKey)
}

// markFolderDeleted records a folder address as deleted this session, so it is
// suppressed immediately even before the NIP-09 kind-5 propagates (relays don't
// reliably honour deletions of addressable events).
func (d *Dashboard) markFolderDeleted(addr string) {
	d.mu.Lock()
	d.deletedFolders[addr] = true
	d.mu.Unlock()
}

// filterDeleted drops folders whose address was deleted this session.
func (d *Dashboard) filterDeleted(pubkey string, fs []folders.Folder) []folders.Folder {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.deletedFolders) == 0 {
		return fs
	}
	out := fs[:0]
	for _, f := range fs {
		if !d.deletedFolders[f.Address(pubkey)] {
			out = append(out, f)
		}
	}
	return out
}

// ServeIndex dispatches: the library when signed in, otherwise the sign-in page.
func (d *Dashboard) ServeIndex(w http.ResponseWriter, r *http.Request) {
	// The library is shown only to a request carrying the session cookie, a
	// server-side session without the cookie (e.g. someone else hitting the port)
	// gets the sign-in page, not your files.
	if sess := d.sessions.ForRequest(r); sess != nil {
		d.serveLibrary(w, r, sess)
		return
	}
	d.serveSignIn(w, r, signInErr(r))
}

// signInErr maps the ?e= hint from a failed NIP-07 round-trip to a message.
func signInErr(r *http.Request) string {
	switch r.URL.Query().Get("e") {
	case "member":
		return "That key isn't a member of this instance."
	case "setup":
		return "No members are set yet, add your npub to members (or owner_npub) in the config, then sign in."
	case "auth":
		return "Sign-in verification failed, try again."
	case "throttled":
		return "Too many sign-in attempts, wait a moment and try again."
	}
	return ""
}

type signInData struct {
	Error string
	Theme string
}

func (d *Dashboard) serveSignIn(w http.ResponseWriter, r *http.Request, errMsg string) {
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.signIn.Execute(w, signInData{Error: errMsg, Theme: themeAttr(r)})
}

type crumb struct {
	Label string
	Href  string
	Here  bool
}

// navFolder is a sidebar folder (Locations → your folder tree).
type navFolder struct {
	Name   string
	Href   string
	Active bool
	Color  string // tag-color preset ("" = none)
	Emoji  string // custom icon emoji ("" = default folder glyph)
}

// navServer is a sidebar server, your sovereign storage locations, with a
// liveness dot. Clickable to filter the library to that server's files.
type navServer struct {
	Label  string
	Host   string
	Href   string
	OK     bool
	Local  bool
	Active bool
	Count  int
}

// navPeer is one backup peer in the sidebar: a status row (backed-up count +
// reachability), not a browse filter. Numbers come from the replication driver's
// last pass, so a peer with no pass yet reads as Pending.
type navPeer struct {
	Label   string
	Host    string
	Href    string // links to Settings > Peers (manage), peers aren't browse targets
	Present int    // local blobs confirmed on the peer
	Total   int    // local blobs to back up
	Pct     int    // Present/Total percentage, shown only when Behind
	Synced  bool   // reachable and Present >= Total (green dot, no number)
	Behind  bool   // reachable but not fully backed up (amber dot + Pct)
	OK      bool   // reachable on the last pass
	Pending bool   // the driver hasn't reported on this peer yet
}

// fileItem is one thing in the current folder: a subfolder or a blob (public or
// private). One shape drives both the icon grid and the list view.
type fileItem struct {
	Name             string
	Named            bool // a real display name exists (vs. Short, the fallback hash id)
	Sha              string
	Short            string
	Kind             string // folder|image|video|audio|doc|archive|file
	Ext              string // short uppercase label for the glyph
	Size             string
	Open             string // where a click goes
	Thumb            string // image src, or "" for a glyph
	Capture          string // for a poster-less video: the blob URL to capture a frame from
	Direct           string // public direct URL (absolute; for the "copy public link" action)
	Private          bool
	CanShare         bool // private + writable + sharing enabled + folder allows: show "Share…"
	CanCopyLink      bool // public + its folder allows sharing: show "Copy public link"
	Local            bool
	Servers          int
	Copies           int    // live copies: declared servers + built-in store
	Health           string // healthy|atrisk|critical|missing (empty for folders)
	IsFolder         bool
	CanWrite         bool   // member/uploader: show mirror + delete in the action bar
	CanMove          bool   // show "Move to…": public files always; private files only in the drive (id-based reparent)
	MoveHref         string // /move?… (empty to hide the menu item)
	RenameHref       string // /rename?…
	IsWallpaper      bool   // this image is the current desktop wallpaper (toggles the menu label)
	FolderID         string // folder d-tag identifier (for delete); folders only
	NewSubHref       string // /folder/new?path=<this folder>… ; folders only
	MoveFolderHref   string // /folder/move?path=<this folder>… ; folders only
	MergeFolderHref  string // /folder/merge?path=<this folder>… ; folders only
	RenameFolderHref string // /folder/rename?path=<this folder>… ; folders only
	DownloadZipHref  string // /app/folder-zip?path=<this folder> ; folders with public files only
	ShareFolderHref  string // /folder/share?path=<this folder> ; folders, sharing on + policy allows
	IsPinned         bool   // pinned favorite: flips the Pin/Unpin menu label
	CanAdopt         bool   // an Unindexed blob that can be pulled into the drive (public, not octet-stream)
	Color            string // folder tag-color preset ("" = none); folders only
	Emoji            string // folder custom-icon emoji ("" = default glyph); folders only
	CustomizeHref    string // /folder/customize?… ; drive folders + writable only ("" hides the menu item)
	Shareable        bool   // folder's own share policy allows links (for the menu toggle label)
	CanPolicy        bool   // show the per-folder share-policy toggle (writable + sharing on)
	Back             string // current view URL, for folder delete's redirect

	bytes    int64 // raw size, for sorting
	uploaded int64 // upload time, for the "recent" sort
}

type libraryData struct {
	AcctNpub           string
	AcctNpubFull       string
	CanUpload          bool
	CanWrite           bool
	BrowserSign        bool   // session signs via the NIP-07 browser bridge → run signer.js
	SignerReconnecting bool   // browser signer bridge is down (e.g. after a restart): show the reconnect banner instead of the degraded/passphrase view
	ReconnectPollHref  string // the banner self-polls this until the signer is back, then reloads the view
	Back               string // current view URL, for the passphrase-unlock redirect
	Flash              string // a one-shot success message (set via the flash cookie by a mutation redirect), shown in the toast region
	ListView           bool
	IconsHref          string
	ListHref           string
	AllFilesHref       string
	PrivateHref        string
	PrivateActive      bool
	SharedActive       bool       // the Shared (share-links) view is the active sidebar item
	Shares             []shareRow // active share-link rows, rendered in the main pane when SharedActive
	SharesPending      bool       // a shared recipient's profile is still resolving; poll /shares again
	UnindexedHref      string     // the Unindexed view (drive-active only)
	UnindexedActive    bool
	UnindexedCount     int // /list blobs with no drive node; row shown only when > 0
	NewFolderHref      string
	UploadHref         string
	UploadTargets      []uploadOpt
	Kinds              []navKind
	Kind               string
	Sort               string
	SortLabel          string
	Dir                string
	SortOpts           []navSort
	AscHref            string
	DescHref           string
	Health             durabilitySummary
	VerifiedAgo        string // "3m ago" when a HEAD-verified scrub has run this session
	SealPollHref       string // /seal-poll?since=… : the seal line's cheap change-check
	AvatarVer          string // cache-busting token for /avatar ("0" when no picture)
	ProfileName        string // display name from kind:0, for the account menu
	Theme              string
	WallpaperSha       string // desktop image behind the window ("" = none)
	DurabilityHref     string // /durability + current view scope, so the panel opens scoped
	AtRoot             bool
	Query              string
	Path               string
	Server             string
	Crumbs             []crumb
	Folders            []navFolder
	Servers            []navServer
	Peers              []navPeer       // private backup peers (out of kind:10063); own sidebar section, backup status not browse
	PeersPollHref      string          // /peers-poll?v=… : live backup-status refresh for the Peers section
	Collapsed          map[string]bool // sidebar section keys the user has folded (folders|kinds|servers|peers)
	PinnedHref         string          // the Pinned view (favorites), a Library-zone nav item
	PinnedActive       bool
	PinnedCount        int
	SharedCount        int // active (non-expired, non-revoked) share links, shown on the "Shared" nav row
	Items              []fileItem
	FileCount          int
	PrivateCount       int
	TotalBytes         string
	MoreHref           string // infinite-scroll sentinel target ("" = no more)
	ClearHref          string // re-render page 1 to clear the bulk selection
}

// buildCrumbs turns a folder path into breadcrumb links (Home / a / b),
// preserving the current view so navigation keeps icons/list.
func buildCrumbs(path, view, kind string) []crumb {
	cr := []crumb{{Label: "Home", Href: viewHref(view, "", "", "", kind), Here: path == ""}}
	if path == "" {
		return cr
	}
	segs := strings.Split(path, "/")
	acc := ""
	for i, s := range segs {
		if s == "" {
			continue
		}
		if acc == "" {
			acc = s
		} else {
			acc = acc + "/" + s
		}
		cr = append(cr, crumb{Label: s, Href: viewHref(view, acc, "", "", kind), Here: i == len(segs)-1})
	}
	return cr
}

// acctMenuData fills the fields the shared avatar dropdown (acctMenuHTML) needs:
// a cache-busting avatar token, the kind:0 display name, the display-shortened
// npub, and the full npub (hidden, for the copy affordance). Shared by the
// library, settings, shares, and help toolbars.
func (d *Dashboard) acctMenuData(sess *session.Session) (avatarVer, profileName, acctNpub, acctNpubFull string) {
	prof := d.profileFor(sess)
	avatarVer = "0"
	if prof.Picture != "" {
		avatarVer = shortHash(prof.Picture)
	}
	full, _ := nip19.EncodePublicKey(sess.Pubkey)
	return avatarVer, prof.Name, shortNpub(full), full
}

// kindAndExt maps a mime type + filename to an icon kind and a short glyph label.
// extKind maps a filename extension (uppercase, no dot) to a display kind, the
// fallback used when a blob's MIME is missing or the generic
// application/octet-stream (e.g. a hash-named file whose server didn't report a
// type). A meaningful MIME always wins; this only fills the gap.
var extKind = map[string]string{
	"JPG": "image", "JPEG": "image", "PNG": "image", "GIF": "image", "WEBP": "image",
	"BMP": "image", "SVG": "image", "AVIF": "image", "HEIC": "image", "TIFF": "image", "ICO": "image",
	"MP4": "video", "MOV": "video", "WEBM": "video", "MKV": "video", "AVI": "video", "M4V": "video", "MPG": "video", "MPEG": "video",
	"MP3": "audio", "WAV": "audio", "FLAC": "audio", "OGG": "audio", "M4A": "audio", "AAC": "audio", "OPUS": "audio",
	"PDF": "doc", "TXT": "doc", "MD": "doc",
	"ZIP": "archive", "TAR": "archive", "GZ": "archive", "TGZ": "archive", "7Z": "archive", "RAR": "archive", "BZ2": "archive", "XZ": "archive",
}

func kindAndExt(mime, name string) (kind, ext string) {
	m := strings.ToLower(mime)
	ext = strings.ToUpper(strings.TrimPrefix(path.Ext(name), "."))
	switch {
	case strings.HasPrefix(m, "image/"):
		kind = "image"
	case strings.HasPrefix(m, "video/"):
		kind = "video"
	case strings.HasPrefix(m, "audio/"):
		kind = "audio"
	case m == "application/pdf" || strings.HasPrefix(m, "text/"):
		kind = "doc"
	case strings.HasPrefix(m, "application/") && m != "application/octet-stream":
		kind = "archive"
	default:
		// MIME is missing or generic: classify by the filename extension instead.
		kind = extKind[ext] // "" when the extension is unknown or absent
	}
	if kind == "" {
		kind = "file"
	}
	if ext == "" {
		ext = map[string]string{"image": "IMG", "video": "VID", "audio": "AUD", "doc": "DOC", "archive": "BIN", "file": "···"}[kind]
	}
	return kind, ext
}

// mimeExt maps the web-renderable MIME types to a canonical lowercase extension,
// so a copied public link ends in the extension Nostr clients key their inline
// preview off (they decide by URL extension, not Content-Type).
var mimeExt = map[string]string{
	"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif", "image/webp": ".webp",
	"image/avif": ".avif", "image/svg+xml": ".svg", "image/bmp": ".bmp", "image/tiff": ".tiff",
	"video/mp4": ".mp4", "video/webm": ".webm", "video/quicktime": ".mov", "video/ogg": ".ogv",
	"audio/mpeg": ".mp3", "audio/ogg": ".ogg", "audio/wav": ".wav", "audio/aac": ".aac", "audio/flac": ".flac",
	"application/pdf": ".pdf",
}

// blobExt returns the lowercase URL extension for a public blob link (".png"),
// preferring the file's own name extension, then its MIME type. Empty when neither
// is known, in which case the link stays a bare hash. Blossom ignores the extension for
// lookup (BUD-01), so this is purely a hint that makes the link preview in clients.
func blobExt(mime, name string) string {
	if e := strings.ToLower(path.Ext(name)); len(e) >= 2 && len(e) <= 6 {
		return e
	}
	m := strings.ToLower(strings.TrimSpace(mime))
	if i := strings.IndexByte(m, ';'); i >= 0 { // drop "; charset=..."
		m = strings.TrimSpace(m[:i])
	}
	return mimeExt[m]
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
}

// viewHref builds a URL, carrying only the non-default view (list) so icon-view
// links stay clean ("/?path=x") while list-view links stay sticky
// ("/?path=x&view=list").
// pageSize bounds how many files render per page. Kept modest so first paint
// stays light (each item carries a full inline action menu); infinite scroll
// fetches the rest as you go.
const pageSize = 72

func pageHref(view, path, server, q, kind string, page int) string {
	base := viewHref(view, path, server, q, kind)
	if page <= 1 {
		return base
	}
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return base + sep + "page=" + strconv.Itoa(page)
}

// uploadOpt is one destination checkbox in the upload panel.
type uploadOpt struct {
	Value   string
	Label   string
	Checked bool
}

// uploadOptsFor reads the remembered preference from the request and builds the
// upload destination checkboxes.
func uploadOptsFor(d *Dashboard, sess *session.Session, r *http.Request) []uploadOpt {
	pref, has := uploadPref(r)
	return d.uploadOpts(sess, pref, has, d.serverNamesOf(r))
}

// uploadOpts lists the upload destinations, the built-in store (members only)
// remoteServers returns the session's servers with the instance's own service_url
// removed. hanami serves that URL itself, so it belongs to the built-in "This
// server" (the local store), not the remote /list set. Folding it in avoids a
// duplicate sidebar row (and its phantom "offline" twin, since a /list to
// ourselves has no signer and fails), a redundant /list request to our own
// endpoint, and double-counting the local store as a separate storage location.
func (d *Dashboard) remoteServers(servers []string) []string {
	self := normalizeServer(d.cfg.ServiceURL)
	if self == "" {
		return servers
	}
	out := make([]string, 0, len(servers))
	for _, s := range servers {
		if normalizeServer(s) == self {
			continue
		}
		out = append(out, s)
	}
	return out
}

// peerList returns the configured/persisted federation peers (empty if none).
func (d *Dashboard) peerList() []peers.Peer {
	if d.cfg.PeerStore() == nil {
		return nil
	}
	return d.cfg.PeerStore().List()
}

// navPeers builds the sidebar's backup-peer rows from the peer list and the
// replication driver's last-known status. Cheap: no network, just the cached
// per-peer counts.
func (d *Dashboard) navPeers() []navPeer {
	list := d.peerList()
	if len(list) == 0 {
		return nil
	}
	out := make([]navPeer, 0, len(list))
	for _, p := range list {
		if p.URL == "" {
			continue // inbound-only peer: an authorization, not a backup target to show status for
		}
		np := navPeer{Label: peerLabel(p), Host: hostOf(p.URL), Href: "/settings?p=peers"}
		if st, ok := d.getPeerStatus(p.URL); ok {
			np.Present, np.Total, np.OK = st.Present, st.Total, st.Reachable
			np.Synced = st.synced()
			np.Behind = st.Reachable && !np.Synced
			np.Pct = st.pct()
		} else {
			np.Pending = true
		}
		out = append(out, np)
	}
	return out
}

// peerLabel is a peer's display name, falling back to its host.
func peerLabel(p peers.Peer) string {
	if p.Name != "" {
		return p.Name
	}
	return hostOf(p.URL)
}

// libraryServers is the full set to /list for a render: the public kind:10063
// servers (minus this instance) plus the federation peers, deduped. Peers are
// listed so their blobs and placement show, but stay a separate sidebar section.
func (d *Dashboard) libraryServers(sess *session.Session) []string {
	seen := map[string]bool{}
	var out []string
	add := func(u string) {
		n := normalizeServer(u)
		if n == "" || seen[n] {
			return
		}
		seen[n] = true
		out = append(out, u)
	}
	for _, s := range d.remoteServers(sess.Servers) {
		add(s)
	}
	// Peers are a pure backup tier, never browse locations, so they are NOT in the
	// library server set. Their backup status is surfaced separately (navPeers).
	return out
}

// plus each declared server, pre-checked from the remembered preference, or all
// checked when there's no preference yet.
func (d *Dashboard) uploadOpts(sess *session.Session, pref map[string]bool, hasPref bool, names map[string]string) []uploadOpt {
	checked := func(v string) bool { return !hasPref || pref[v] }
	var opts []uploadOpt
	if d.cfg.IsMember(sess.Pubkey) {
		opts = append(opts, uploadOpt{Value: localTarget, Label: "This server", Checked: checked(localTarget)})
	}
	for _, srv := range d.remoteServers(sess.Servers) {
		opts = append(opts, uploadOpt{Value: srv, Label: serverLabel(names, srv), Checked: checked(srv)})
	}
	return opts
}

// scopeItems selects the public blobs and private entries that belong in a view,
// by the same rules the library render uses: a server location (flat), true root
// (loose files, folders shown separately), a kind/search firehose (path=""), or a
// folder (its members). livePlacement resolves a private ciphertext's real "is it
// on the built-in server" for the server view. Shared by the render and the
// durability panel so both scope identically. Per-item kind/search filtering is
// applied by the caller.
func (d *Dashboard) scopeItems(pubkey string, folderList []folders.Folder, lib library.Library, priv privatelist.PrivateList, livePlacement map[string]*library.Item, server, path, kind string) (pubItems []library.Item, privEntries []privatelist.PrivateEntry) {
	switch {
	case server != "":
		// A server location uses HEAD-verified placement (correctedServers), not the
		// raw /list set, so a server that under-reports /list (nostr.build) still
		// shows everything it actually holds, matching its sidebar count.
		for _, it := range lib.Items {
			here := it.Local
			if server != "local" {
				here = serverHolds(d.verified.correctedServers(pubkey, it.SHA256, it.Servers), server)
			}
			if here {
				pubItems = append(pubItems, it)
			}
		}
		for _, e := range priv.Entries {
			here := false
			if server == "local" {
				if lit := livePlacement[e.SHA256]; lit != nil {
					here = lit.Local
				}
			} else {
				ls := e.Servers
				if lit := livePlacement[e.SHA256]; lit != nil {
					ls = lit.Servers
				}
				here = serverHolds(d.verified.correctedServers(pubkey, e.SHA256, ls), server)
			}
			if here {
				privEntries = append(privEntries, e)
			}
		}
	case path == "" && kind == "":
		foldered := folderedShas(folderList)
		for _, it := range lib.Items {
			if !foldered[it.SHA256] {
				pubItems = append(pubItems, it)
			}
		}
		for _, e := range priv.Entries {
			if e.FolderPath == "" {
				privEntries = append(privEntries, e)
			}
		}
	case path == "":
		pubItems, privEntries = lib.Items, priv.Entries
	default:
		inFolder := map[string]bool{}
		if cur := folders.FolderAt(folderList, path); cur != nil {
			for _, s := range cur.SHAs {
				inFolder[s] = true
			}
		}
		for _, it := range lib.Items {
			if inFolder[it.SHA256] {
				pubItems = append(pubItems, it)
			}
		}
		for _, e := range priv.Entries {
			if e.FolderPath == path {
				privEntries = append(privEntries, e)
			}
		}
	}
	return pubItems, privEntries
}

// copiesFrom is a blob's live copy count from an already-resolved placement set:
// the servers holding it plus the built-in store when it does. The single home of
// the "+1 for local" rule, so the render, durability panel, and footer can't drift.
func copiesFrom(servers []string, local bool) int {
	n := len(servers)
	if local {
		n++
	}
	return n
}

// copyCount resolves HEAD-corrected placement for (pubkey, sha) and counts copies,
// including any synced backup peers (a peer copy is a real off-instance copy). Used
// where the caller doesn't already hold the corrected slice (the health summaries); the
// render loop, which needs the slice for the direct URL, calls correctedServers +
// copiesFrom directly and adds syncedPeerCopies itself.
func (d *Dashboard) copyCount(pubkey, sha string, listServers []string, local bool) int {
	return copiesFrom(d.verified.correctedServers(pubkey, sha, listServers), local) + d.syncedPeerCopies()
}

// syncedPeerCopies is how many backup peers currently hold a full copy of the member's
// blobs. Peer backup is additive and all-or-nothing per pass, so a synced peer holds
// every blob the member owns; each therefore counts as one durable off-instance copy of
// every blob. (An unsynced peer, still catching up, is not counted, since it may not
// hold a given blob yet.)
func (d *Dashboard) syncedPeerCopies() int {
	n := 0
	for _, p := range d.peerList() {
		if p.URL == "" {
			continue
		}
		if st, ok := d.getPeerStatus(p.URL); ok && st.synced() {
			n++
		}
	}
	return n
}

// effectiveTarget clamps the configured redundancy target to what's actually
// ACHIEVABLE for this member: the built-in store (+1), plus their declared remote Blossom
// servers, plus synced backup peers. Without this, a target of 3 on a 2-server setup
// marks every file "at risk" forever, since a third copy is impossible. So "at risk" now
// means "below what you could have," not "below an arbitrary number." Derived from the
// session's configured servers (not the hydrated listing), so it's stable regardless of
// which servers happened to answer this render.
func (d *Dashboard) effectiveTarget(sess *session.Session) int {
	dest := d.locationCount(sess)
	t := d.redundancyTarget()
	if t > dest {
		t = dest
	}
	if t < 1 {
		t = 1
	}
	return t
}

// locationCount is how many distinct places a file can live for this member: the built-in
// store (+1), their declared remote Blossom servers, and synced backup peers. It is the
// SINGLE source of truth for "how many locations do I have": effectiveTarget clamps to it,
// the Settings storage card shows it, and durabilitySummary.SingleLocation tests it. Keeping
// these three off one function stops them drifting (they used to disagree about peers and
// about configured-vs-achievable, which produced false "you have only one copy" claims).
func (d *Dashboard) locationCount(sess *session.Session) int {
	return 1 + len(d.remoteServers(sess.Servers)) + d.syncedPeerCopies()
}

// classifyPub decides whether a public library item belongs in the current view
// and returns its display name (with a short-hash fallback), kind, and glyph ext.
// Shared by the render loop and scopedHealth so the grid, footer, and durability
// panel agree on exactly what a view contains.
func classifyPub(it library.Item, privateShas map[string]bool, pred blossom.Predicate, kind string, privateView, unindexedView bool, nameBySha, typeBySha map[string]string) (name, itemKind, ext string, visible bool) {
	if privateShas[it.SHA256] {
		return "", "", "", false // a private ciphertext never renders as a public file
	}
	if pred != nil && !pred(blossom.BlobDescriptor{SHA256: it.SHA256, Type: it.Type}) {
		return "", "", "", false
	}
	name = nameBySha[it.SHA256]
	if name == "" {
		name = short(it.SHA256)
	}
	itemKind, ext = kindAndExt(effType(typeBySha[it.SHA256], it.Type), name)
	// The Unindexed view lists its items regardless of the kind filter (it is its
	// own scope), so it isn't narrowed to a content kind.
	visible = !privateView && (unindexedView || kind == "" || itemKind == kind)
	return name, itemKind, ext, visible
}

// classifyPriv is the private-entry analogue of classifyPub.
func classifyPriv(e privatelist.PrivateEntry, pred blossom.Predicate, kind string, privateView bool) (name, itemKind, ext string, visible bool) {
	if pred != nil && !pred(blossom.BlobDescriptor{SHA256: e.SHA256, Type: e.Type}) {
		return "", "", "", false
	}
	name = e.Name
	if name == "" {
		name = short(e.SHA256)
	}
	itemKind, ext = kindAndExt(e.Type, name)
	visible = privateView || kind == "" || itemKind == kind
	return name, itemKind, ext, visible
}

// fillDeferred completes the page-window file cards with the fields that are too
// costly to build for every in-scope item: the Move/Rename modal hrefs (two
// url.Encode each) and the thumbnail/capture source (a stat syscall for videos).
// serveLibrary builds the cheap fields (name, kind, health, sort keys) for the
// whole scope so it can sort, then calls this on only the rendered slice.
func (d *Dashboard) fillDeferred(items []fileItem, sess *session.Session, showThumbs bool, path, back string) {
	for i := range items {
		it := &items[i]
		if it.IsFolder {
			continue // folder cells carry their own hrefs, set at build time
		}
		it.MoveHref = opHref("/move", it.Sha, path, back)
		it.RenameHref = opHref("/rename", it.Sha, path, back)
		if !showThumbs {
			continue
		}
		switch {
		case it.Private:
			// A private thumbnail needs a signer to decrypt; skip for view-only members.
			if !sess.CanUpload() {
				continue
			}
			switch it.Kind {
			case "image":
				it.Thumb = it.Open // the decrypted blob itself is the <img> src (/thumb can't decode ciphertext)
			case "video":
				it.Thumb, it.Capture = d.posterURLs(sess.Pubkey, it.Sha, true)
			}
		default:
			switch it.Kind {
			case "image":
				it.Thumb = "/thumb?sha=" + it.Sha // proxied + resized (works for local and remote blobs)
			case "video":
				it.Thumb, it.Capture = d.posterURLs(sess.Pubkey, it.Sha, false)
			}
		}
	}
}

// serverHolds reports whether a server (by URL, slash-insensitive) is in a blob's
// corrected placement set.
func serverHolds(corrected []string, server string) bool {
	server = trimSlash(server)
	for _, s := range corrected {
		if trimSlash(s) == server {
			return true
		}
	}
	return false
}

// folderedShas is the set of blob hashes that belong to at least one named
// folder, used to keep the root view showing only loose files (a file lives in
// one place, not duplicated at root and inside its folder).
func folderedShas(fs []folders.Folder) map[string]bool {
	m := map[string]bool{}
	for _, f := range fs {
		if f.Path == "" {
			continue // the root pseudo-folder isn't a filing target
		}
		for _, s := range f.SHAs {
			m[s] = true
		}
	}
	return m
}

// opHref builds a Move/Rename modal URL, carrying the file's sha, the current
// folder context, and the return URL (all properly query-encoded so a Back that
// itself contains query separators survives).
// viewBackURI is the current view's URL with the infinite-scroll pagination
// params stripped, so a redirect back after an action lands on the real, styled
// view (page 1) rather than a bare "&partial=1" fragment.
func viewBackURI(u *url.URL) string {
	q := u.Query()
	q.Del("page")
	q.Del("partial")
	if len(q) == 0 {
		return u.Path
	}
	return u.Path + "?" + q.Encode()
}

func opHref(base, sha, path, back string) string {
	q := url.Values{"sha": {sha}, "path": {path}, "back": {back}}
	return base + "?" + q.Encode()
}

// viewHref builds a location URL. path (a folder) and server (a Blossom
// location) are the two mutually-exclusive location selectors; only the
// non-default view (list) is carried, so icon-view links stay clean.
// subtreeFileCounts maps each folder path to the number of files in its WHOLE subtree
// (its own direct files plus every descendant folder's), by adding each folder's direct
// count to itself and all its ancestors. So a container folder counts everything nested
// inside it instead of only its direct children.
func subtreeFileCounts(folderList []folders.Folder) map[string]int {
	out := map[string]int{}
	for _, f := range folderList {
		n := len(f.SHAs)
		if f.Path == "" || n == 0 {
			continue
		}
		for p := f.Path; p != ""; {
			out[p] += n
			if i := strings.LastIndex(p, "/"); i >= 0 {
				p = p[:i]
			} else {
				p = ""
			}
		}
	}
	return out
}

func viewHref(view, path, server, q, kind string) string {
	v := url.Values{}
	if view == "list" {
		v.Set("view", "list")
	}
	if path != "" {
		v.Set("path", path)
	}
	if server != "" {
		v.Set("server", server)
	}
	if q != "" {
		v.Set("q", q)
	}
	if kind != "" {
		v.Set("kind", kind)
	}
	if len(v) == 0 {
		return "/"
	}
	return "/?" + v.Encode()
}

// viewToggleHref is viewHref for the icon/list toggle buttons only: it ALWAYS carries an
// explicit view param (even for "icons"), so clicking Icons from a saved "list" view
// actually overrides the preference. Ordinary links use viewHref, which keeps "icons"
// paramless (the clean default URL).
func viewToggleHref(view, path, server, q, kind string) string {
	v := url.Values{}
	v.Set("view", view)
	if path != "" {
		v.Set("path", path)
	}
	if server != "" {
		v.Set("server", server)
	}
	if q != "" {
		v.Set("q", q)
	}
	if kind != "" {
		v.Set("kind", kind)
	}
	return "/?" + v.Encode()
}

// sortFileItems orders files by the chosen field/direction (stable, so ties keep
// their listing order). Folders are handled separately (they always lead).
func sortFileItems(items []fileItem, by, dir string) {
	less := func(a, b fileItem) bool {
		switch by {
		case "size":
			return a.bytes < b.bytes
		case "recent":
			return a.uploaded < b.uploaded
		case "copies":
			return a.Copies < b.Copies
		default: // name
			return strings.ToLower(a.Name) < strings.ToLower(b.Name)
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if dir == "desc" {
			return less(items[j], items[i])
		}
		return less(items[i], items[j])
	})
}

// sortHref is a location URL with the current filters plus a sort field + dir.
func sortHref(view, path, server, q, kind, sort, dir string) string {
	base := viewHref(view, path, server, q, kind)
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return base + sep + "sort=" + sort + "&dir=" + dir
}

// navSort is a sort-menu option.
type navSort struct {
	Label  string
	Href   string
	Active bool
}

// kindMeta drives the sidebar "Kinds" filter: the display kinds from
// kindAndExt, in order, with a glyph. Keys match fileItem.Kind exactly so a
// filter always matches the glyph shown in the grid.
var kindMeta = []struct{ Key, Label, Glyph string }{
	{"image", "Images", "▣"},
	{"video", "Videos", "▶"},
	{"audio", "Audio", "♪"},
	{"doc", "Documents", "▧"},
	{"archive", "Archives", "▤"},
	{"file", "Other", "·"},
}

func validKind(k string) bool {
	for _, m := range kindMeta {
		if m.Key == k {
			return true
		}
	}
	return false
}

func kindLabel(k string) string {
	switch k {
	case privateKind:
		return "Private"
	case unindexedKind:
		return "Unindexed"
	case pinnedKind:
		return "Pinned"
	}
	for _, m := range kindMeta {
		if m.Key == k {
			return m.Label
		}
	}
	return k
}

// privateKind is the pseudo-kind that filters the library to encrypted files,
// an orthogonal axis to the content kinds (image/video/…), so it's its own view.
const privateKind = "private"

// unindexedKind is the pseudo-kind for the Unindexed view: /list blobs the drive
// doesn't index (interop uploads, or not-yet-migrated bytes).
const unindexedKind = "__unindexed__"

// pinnedKind is the pseudo-kind for the Pinned view: your pinned favorite files and
// folders (hanami/pins), regardless of where they live.
const pinnedKind = "__pinned__"

// unindexedOf returns the session's unindexed /list items (bytes with no drive
// node), computed during hydration. Empty when the drive is off or everything is
// indexed.
func (d *Dashboard) unindexedOf(ctx context.Context, sess *session.Session) []library.Item {
	d.cachedView(ctx, sess) // warm the cache
	d.mu.Lock()
	defer d.mu.Unlock()
	if c, ok := d.cache[sess.Pubkey]; ok {
		return c.unindexed
	}
	return nil
}

// withUnindexed appends the session's unindexed (loose) blobs to a drive-filtered
// library, so durability (health, scrub, repair) and placement (mirror/transfer) cover
// every blob on the operator's servers, not just the drive-organized ones. Blossom stores
// blobs regardless of the drive, so an un-filed upload must be protected the same as a
// filed one. keepDriveBlobs splits kept vs unindexed disjointly, so there are no dupes.
func (d *Dashboard) withUnindexed(ctx context.Context, sess *session.Session, lib library.Library) library.Library {
	un := d.unindexedOf(ctx, sess)
	if len(un) == 0 {
		return lib
	}
	items := make([]library.Item, 0, len(lib.Items)+len(un))
	items = append(items, lib.Items...)
	items = append(items, un...)
	lib.Items = items
	lib.TotalBlobs = len(items)
	return lib
}

// navKind is a sidebar "Kinds" filter row.
type navKind struct {
	Label  string
	Glyph  string
	Count  int
	Href   string
	Active bool
}

func (d *Dashboard) serveLibrary(w http.ResponseWriter, r *http.Request, sess *session.Session) {
	query := r.URL.Query().Get("q")

	// Browsing state: view mode, sort field, direction. A URL param wins; else
	// the saved default (cookie); else the built-in default. An explicit param
	// updates the cookie so the choice sticks.
	prefs := d.effectivePrefs(r)
	qView, qSort, qDir := r.URL.Query().Get("view"), r.URL.Query().Get("sort"), r.URL.Query().Get("dir")
	view := prefs.View
	if qView == "list" || qView == "icons" {
		view = qView
	}
	sortBy := prefs.Sort
	if validSort(qSort) {
		sortBy = qSort
	}
	dir := prefs.Dir
	if qDir == "asc" || qDir == "desc" {
		dir = qDir
	}
	if view != prefs.View || sortBy != prefs.Sort || dir != prefs.Dir {
		// A param actually changed the resolved view/sort/dir: persist it (cold-safely,
		// preserving every other pref). Only on a real change, so ordinary navigation
		// (which now carries ?view= for both modes) doesn't republish prefs every click.
		d.prefsCache.writeSynced(w, r, func(p uiPrefs) uiPrefs {
			p.View, p.Sort, p.Dir = view, sortBy, dir
			return p
		})
	}
	// Whether to render image thumbnails in the current view.
	showThumbs := prefs.GridThumbs
	if view == "list" {
		showThumbs = prefs.ListThumbs
	}

	// server (a Blossom location) and path (a folder) are mutually exclusive;
	// server wins when both are set.
	server := r.URL.Query().Get("server")
	path := ""
	if server == "" {
		path = strings.Trim(r.URL.Query().Get("path"), "/")
	}
	// kind filters the file list to one display kind (image/video/…). When set,
	// the view goes flat, subfolders are hidden, like a search result.
	kind := r.URL.Query().Get("kind")
	privateView := kind == privateKind     // show only encrypted files
	unindexedView := kind == unindexedKind // /list blobs with no drive node
	pinnedView := kind == pinnedKind       // show only pinned favorites (files + folders)
	// Keep these pseudo-kinds (valid views, not content kinds); resetting them would
	// fall through to root behavior, rendering folders and hiding their items.
	if !validKind(kind) && !privateView && !unindexedView && !pinnedView {
		kind = ""
	}

	// A NIP-07 first paint can't sign, so both private files and the /list tokens
	// fail. Capture readiness before the render, then once signer.js is polling
	// re-fetch this view once (helm swaps it in without a full reload, so the poll
	// loop survives) to reveal private files AND the server listings. ?unlock=1
	// bounds it to a single retry.
	signerReady := d.signerReady(sess)
	folderList, priv, lib := d.cachedView(r.Context(), sess)
	nameBySha := d.nameMap(r.Context(), sess, folderList)
	typeBySha := d.typeMap(r.Context(), sess)   // drive-node type, a fallback when /list carries none
	nodeMeta := d.publicMeta(r.Context(), sess) // per-owner drive-node metadata (uploaded time), authoritative over the shared blob row

	// A NIP-07 browser signer's bridge is down (notably right after a service restart): the
	// drive key can't decrypt, so the drive is unavailable and the view would otherwise fall
	// to an empty/unindexed screen (reads as "my data is gone"). Instead show a reconnect
	// banner that self-polls until the signer is back, then reloads the real view.
	signerReconnecting := usesBrowserSigner(sess) && !signerReady

	// The Shared view reuses this whole shell but renders the share list in the main
	// pane, not the file grid, so the entire grid pipeline (livePlacement, scopeItems,
	// per-item display building, folder items) is discarded work for it. Skip it. The
	// sidebar data (folders/kinds/servers/peers, memoized counts) and chrome below
	// still run, and atRoot health uses libraryHealth, so the footer stays correct.
	sharedView := r.URL.Path == "/shares"

	// livePlacement: sha -> its cross-server library entry, so private files can
	// borrow the real placement of their (same-pubkey) encrypted blob.
	livePlacement := map[string]*library.Item{}
	var pubItems []library.Item
	var privEntries []privatelist.PrivateEntry
	if !sharedView {
		for i := range lib.Items {
			livePlacement[lib.Items[i].SHA256] = &lib.Items[i]
		}
		// Which files belong in the current view (shared with the durability modal so
		// the footer and the panel always agree on scope).
		pubItems, privEntries = d.scopeItems(sess.Pubkey, folderList, lib, priv, livePlacement, server, path, kind)
		if unindexedView {
			// The Unindexed view is a flat list of /list blobs with no drive node,
			// held aside during hydration, not part of the drive library.
			pubItems, privEntries = d.unindexedOf(r.Context(), sess), nil
			for i := range pubItems {
				livePlacement[pubItems[i].SHA256] = &pubItems[i]
			}
		}
		if pinnedView {
			// The Pinned view spans the whole library regardless of folder; the item
			// loops below keep only pinned shas (livePlacement already covers lib.Items).
			pubItems, privEntries = lib.Items, priv.Entries
		}
	}
	fp := newFolderPolicy(folderList) // O(1) share-policy lookups, built once per render
	blockedShas := fp.blockedShas()   // public blobs in a non-shareable folder subtree
	names := d.serverNamesOf(r)       // user's server display names (kind:30078)
	serverCrumb := ""
	if server != "" {
		serverCrumb = "This server"
		if server != "local" {
			serverCrumb = serverLabel(names, server)
		}
	}

	pred := blossom.ParseQuery(query)

	// Subfolders (navigation) show above the files, but not in a server view,
	// which is a flat list of that server's blobs.
	canWrite := sess.CanUpload() || d.cfg.IsMember(sess.Pubkey)
	// In the drive, a private file is a node with a parent, so it can be moved
	// between folders like a public file (legacy couldn't, folder membership was a
	// public-event mechanism). driveOn gates that private "Move to…".
	driveOn := d.hasDrive(r.Context(), sess)
	// The "back" URL (where move/rename/delete redirect to) must be the real view,
	// never an infinite-scroll fragment: files loaded via ?page=N&partial=1 would
	// otherwise carry that bare-fragment URL as their back and dump you onto it.
	backURI := viewBackURI(r.URL)
	pins := d.effectivePins(r) // pinned favorites: flip the Pin/Unpin label + drive the Pinned view
	pinnedShas := map[string]bool{}
	for _, p := range pins {
		if p.Kind == "file" {
			pinnedShas[p.ID] = true
		}
	}

	// Recursive file count per folder path, so a container folder (e.g. "Screenshots",
	// whose files all live in subfolders) reflects everything inside it, not "0 items".
	subtreeCount := subtreeFileCounts(folderList)
	folderItems := make([]fileItem, 0)
	{
		var folderSrc []folders.Folder
		if pinnedView {
			for _, f := range folderList {
				if isPinned(pins, "folder", f.Identifier) {
					folderSrc = append(folderSrc, f)
				}
			}
		} else if !sharedView && server == "" && kind == "" {
			folderSrc = folders.ChildFolders(folderList, path)
		}
		for _, f := range folderSrc {
			folderItems = append(folderItems, fileItem{
				Name:             f.Name,
				Kind:             "folder",
				IsFolder:         true,
				Open:             viewHref(view, f.Path, "", "", ""),
				Servers:          len(f.SHAs),
				Size:             fmt.Sprintf("%d item%s", subtreeCount[f.Path], plural(subtreeCount[f.Path])),
				CanWrite:         canWrite,
				FolderID:         f.Identifier,
				IsPinned:         isPinned(pins, "folder", f.Identifier),
				Color:            f.Color,
				Emoji:            f.Emoji,
				CustomizeHref:    customizeHref(driveOn, canWrite, f.Identifier, backURI),
				NewSubHref:       opHref("/folder/new", "", f.Path, backURI),
				MoveFolderHref:   opHref("/folder/move", "", f.Path, backURI),
				MergeFolderHref:  opHref("/folder/merge", "", f.Path, backURI),
				RenameFolderHref: opHref("/folder/rename", "", f.Path, backURI),
				DownloadZipHref:  folderZipHref(f),
				ShareFolderHref:  d.folderShareHref(fp, f, canWrite),
				Shareable:        f.Shareable(),
				CanPolicy:        canWrite && d.sharingOn(),
				Back:             backURI,
			})
		}
	}

	// kindCounts tallies files per display kind across ALL of your files, not just
	// the current location, so the sidebar Kinds match what clicking one shows:
	// the global firehose of that type across every folder and server. Populated
	// below, once privateShas is known.
	kindCounts := map[string]int{}
	// Per-item durability target for the card health dots + the seal-line total,
	// accumulated in the render loop below so the footer needn't re-derive it in a
	// second pass. A scoped view's total IS what the loop renders; true "All Files"
	// (atRoot) instead reports the whole library (libraryHealth), since the root
	// grid deliberately shows only loose files.
	// The target is clamped to what's ACHIEVABLE (built-in + servers + synced peers), so
	// a file that's on every place it can be reads as safe, not "at risk" against an
	// impossible number. peerCopies is added to every blob's count (a synced peer holds
	// them all); the private loop gets it via copyCount.
	target := d.effectiveTarget(sess)
	peerCopies := d.syncedPeerCopies()
	viewSummary := durabilitySummary{Target: target, Locations: d.locationCount(sess)}
	atRoot := server == "" && path == "" && query == "" && kind == ""
	// A private file's ciphertext is content-addressed like any blob, so it can
	// surface in the public listing (notably once stored in the built-in server,
	// which lists every blob it holds). It must never render as a public file, it
	// belongs only to the private view, keyed by the same sha.
	privateShas := make(map[string]bool, len(priv.Entries))
	for _, e := range priv.Entries {
		privateShas[e.SHA256] = true
	}

	// Global Kinds tally: every public blob (minus the private ciphertexts, which
	// count as their decrypted kind) plus every private file, regardless of the
	// current view. The result is whole-library and cache-scoped (it only changes
	// when cachedView rebuilds), so memoize it on the cache entry rather than
	// rescanning the entire library on every render.
	if memo := d.cachedKindCounts(sess.Pubkey); memo != nil {
		kindCounts = memo
	} else {
		for i := range lib.Items {
			if privateShas[lib.Items[i].SHA256] {
				continue
			}
			k, _ := kindAndExt(effType(typeBySha[lib.Items[i].SHA256], lib.Items[i].Type), nameBySha[lib.Items[i].SHA256])
			kindCounts[k]++
		}
		for _, e := range priv.Entries {
			k, _ := kindAndExt(e.Type, e.Name)
			kindCounts[k]++
		}
		d.storeKindCounts(sess.Pubkey, kindCounts)
	}

	fileItems := make([]fileItem, 0)
	for _, it := range pubItems {
		name, itemKind, ext, visible := classifyPub(it, privateShas, pred, kind, privateView, unindexedView, nameBySha, typeBySha)
		if pinnedView {
			visible = pinnedShas[it.SHA256] && !privateShas[it.SHA256] // pinned public files only
		}
		if !visible {
			continue
		}
		named := nameBySha[it.SHA256] != ""
		// Correct the /list placement with HEAD-verified truth (a server can hold
		// a blob it doesn't /list, or list one it dropped), so counts are real.
		servers := d.verified.correctedServers(sess.Pubkey, it.SHA256, it.Servers)
		// Absolute public URL: prefer a server that actually holds the blob, else
		// this instance. Always absolute so "copy public link" yields a usable URL.
		base := strings.TrimRight(d.cfg.ServiceURL, "/")
		if !it.Local && len(servers) > 0 {
			base = strings.TrimRight(servers[0], "/")
		}
		// Append a canonical extension so the copied link previews in Nostr clients
		// (they decide by URL extension; the server ignores it and serves by hash).
		direct := base + "/" + it.SHA256 + blobExt(effType(typeBySha[it.SHA256], it.Type), name)
		copies := copiesFrom(servers, it.Local) + peerCopies
		hs := healthState(copies, target)
		bump(&viewSummary, hs)
		// Thumb/Capture and the Move/Rename hrefs are deferred to the page window
		// (fillDeferred, below): they cost a stat syscall + two url.Encode each, and
		// only the ~pageSize visible cards need them, not every in-scope file.
		fileItems = append(fileItems, fileItem{
			Name: name, Named: named, Sha: it.SHA256, Short: short(it.SHA256),
			Kind: itemKind, Ext: ext, Size: humanBytes(it.Size),
			Open: "/blob?sha=" + it.SHA256, Direct: direct,
			CanShare:    canWrite && d.sharingOn() && !blockedShas[it.SHA256],
			CanCopyLink: !blockedShas[it.SHA256],
			Local:       it.Local, Servers: len(servers), Copies: copies, Health: hs, CanWrite: canWrite, CanMove: canWrite,
			IsWallpaper: it.SHA256 == prefs.Wallpaper, Back: backURI,
			IsPinned: isPinned(pins, "file", it.SHA256),
			CanAdopt: unindexedView && it.Type != "application/octet-stream",
			bytes:    it.Size, uploaded: preferUploaded(nodeMeta[it.SHA256].UploadedAt, it.Uploaded),
		})
	}
	for _, e := range privEntries {
		name, itemKind, ext, visible := classifyPriv(e, pred, kind, privateView)
		if pinnedView {
			visible = pinnedShas[e.SHA256] // pinned private files only
		}
		if !visible {
			continue
		}
		named := e.Name != ""
		var size int64
		if e.Size != nil {
			size = *e.Size
		}
		open := "/app/private-blob?sha=" + e.SHA256
		// Live placement: the encrypted blob lists under the same pubkey, so the
		// cross-server library knows where it actually is; fall back to the
		// entry's declared servers if the listing hasn't caught it. HEAD-verified
		// truth corrects both, like the public path.
		listServers := e.Servers
		local := false
		var uploaded int64
		if lit := livePlacement[e.SHA256]; lit != nil {
			listServers = lit.Servers
			local = lit.Local
			uploaded = lit.Uploaded // so private files sort by recency like public ones
		}
		copies := d.copyCount(sess.Pubkey, e.SHA256, listServers, local)
		hs := healthState(copies, target)
		bump(&viewSummary, hs)
		fileItems = append(fileItems, fileItem{
			Name: name, Named: named, Sha: e.SHA256, Short: short(e.SHA256),
			Kind: itemKind, Ext: ext, Size: humanBytes(size),
			Open: open, Private: true,
			Local: local, Servers: copies, Copies: copies, Health: hs,
			// Thumb/Capture and the Move/Rename hrefs are deferred to the page window
			// (fillDeferred, below). Renaming re-encrypts the name (drive: one node edit).
			// Move to another folder works in the drive (id-based reparent); Copy stays
			// public-only (private ciphertext replication is limited to permissive servers).
			// Deleting a private file rewrites the encrypted list, so it needs a signer
			// (not just membership).
			CanWrite: sess.CanUpload(),
			CanMove:  sess.CanUpload() && driveOn,
			CanShare: sess.CanUpload() && d.sharingOn() && !fp.blockedPath(e.FolderPath),
			IsPinned: isPinned(pins, "file", e.SHA256),
			bytes:    size,
			uploaded: uploaded,
		})
	}

	sortFileItems(fileItems, sortBy, dir)

	// Seal-line / durability-panel total: the loop tally for a scoped view; the
	// whole library for true "All Files" (the root grid shows only loose files, so
	// its tally would undercount). The panel (Durability handler) re-derives the
	// same via viewHealth, using the shared classifiers/copyCount so they agree.
	viewHealthSummary := viewSummary
	if atRoot {
		viewHealthSummary = d.libraryHealth(r.Context(), sess)
	}

	// Load files in pages, appended as you scroll (infinite scroll) rather than
	// discrete numbered pages, a responsive grid can never fill its last row at
	// a page boundary, so there is no boundary. Folders show once, above page 1.
	totalFiles := len(fileItems)
	page := 1
	if p, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && p > 1 {
		page = p
	}
	start := (page - 1) * pageSize
	if start > totalFiles {
		start = totalFiles
	}
	end := start + pageSize
	if end > totalFiles {
		end = totalFiles
	}
	partial := r.URL.Query().Get("partial") == "1"
	// An infinite-scroll append (partial, page ≥ 2) is files-only, folders were
	// already drawn on page 1. But a page-1 partial is an in-place GRID RESET
	// (Clear-selection, or refreshGrid after a delete), which replaces the whole
	// grid, so it must include the folder cells or they'd vanish until a reload.
	var items []fileItem
	if partial && page > 1 {
		items = append(items, fileItems[start:end]...)
	} else {
		items = append(append([]fileItem{}, folderItems...), fileItems[start:end]...)
	}
	// Fill the deferred per-item fields (Move/Rename hrefs + thumbnail) for just this
	// page's cells. Building them for every in-scope file (then paginating) was O(N)
	// url.Encode + stat syscalls per page and O(N^2) to scroll a large view; here it
	// is bounded to the ~pageSize cards actually rendered. Folder cells carry their
	// own hrefs and no thumbnail, so they are skipped.
	d.fillDeferred(items, sess, showThumbs, path, backURI)
	// The scroll sentinel fetches the next page's cells (partial) and appends.
	moreHref := ""
	if end < totalFiles {
		moreHref = pageHref(view, path, server, query, kind, page+1) + "&partial=1"
	}
	// Clear-selection re-renders page 1's grid in place (resets checkboxes). Build
	// the query separator correctly, at the root view pageHref returns a bare "/"
	// with no "?", so a naive "&partial=1" would be a malformed path.
	clearBase := pageHref(view, path, server, query, kind, 1)
	clearSep := "?"
	if strings.Contains(clearBase, "?") {
		clearSep = "&"
	}
	clearHref := clearBase + clearSep + "partial=1"

	// Sidebar: your top-level folders (stable), marking the active branch. Kind
	// is cleared here, picking a folder is a browse, not a filtered result.
	navFolders := make([]navFolder, 0)
	for _, f := range folders.ChildFolders(folderList, "") {
		navFolders = append(navFolders, navFolder{
			Name:   f.Name,
			Href:   viewHref(view, f.Path, "", "", ""),
			Active: server == "" && kind == "" && (path == f.Path || strings.HasPrefix(path, f.Path+"/")),
			Color:  f.Color,
			Emoji:  f.Emoji,
		})
	}

	// Sidebar: Kinds, one row per display kind you own, with global counts. A
	// Kind is a cross-cutting type filter, so clicking it clears the folder/server
	// scope and shows every file of that type (matching the count); clicking the
	// active kind clears the filter.
	navKinds := make([]navKind, 0, len(kindMeta))
	for _, m := range kindMeta {
		c := kindCounts[m.Key]
		if c == 0 && kind != m.Key {
			continue
		}
		target := m.Key
		if kind == m.Key {
			target = "" // clicking the active kind clears the filter
		}
		navKinds = append(navKinds, navKind{
			Label:  m.Label,
			Glyph:  m.Glyph,
			Count:  c,
			Href:   viewHref(view, "", "", query, target),
			Active: kind == m.Key,
		})
	}

	// Toolbar sort control: field options (keeping the current direction) + the
	// two direction choices (keeping the current field).
	sortOpts := make([]navSort, 0, len(sortMeta))
	for _, m := range sortMeta {
		sortOpts = append(sortOpts, navSort{
			Label:  m.Label,
			Href:   sortHref(view, path, server, query, kind, m.Key, dir),
			Active: m.Key == sortBy,
		})
	}
	ascHref := sortHref(view, path, server, query, kind, sortBy, "asc")
	descHref := sortHref(view, path, server, query, kind, sortBy, "desc")

	// Overlay-corrected per-server blob counts (cached with the view, not recomputed
	// per render): /list under-reports (BUD-12), so a sidebar count reflects
	// HEAD-verified placement, matching durability.
	serverCount := d.serverCountsOf(r.Context(), sess)

	// Sidebar: your servers (sovereign locations) + the built-in store, each a
	// clickable location that filters the library to its blobs.
	navServers := make([]navServer, 0, len(lib.Servers)+1)
	for _, s := range lib.Servers {
		navServers = append(navServers, navServer{
			Label:  serverLabel(names, s.URL),
			Host:   s.URL,
			Href:   viewHref(view, "", s.URL, "", ""),
			OK:     s.OK,
			Active: server == s.URL,
			Count:  serverCount[trimSlash(s.URL)],
		})
	}
	localCount, localBytes := d.localStatsOf(r.Context(), sess)
	navServers = append(navServers, navServer{
		Label:  "This server",
		Host:   d.cfg.ServiceURL,
		Href:   viewHref(view, "", "local", "", ""),
		OK:     true,
		Local:  true,
		Active: server == "local",
		Count:  localCount,
	})

	// Breadcrumbs: a folder path, or a single server location. When a kind
	// filter is active, add it as a trailing crumb you can clear.
	crumbs := buildCrumbs(path, view, kind)
	if server != "" {
		crumbs = []crumb{
			{Label: "Home", Href: viewHref(view, "", "", "", kind)},
			{Label: serverCrumb, Here: kind == ""},
		}
	}
	if kind != "" {
		// A clearable trailing chip: click it to drop the filter.
		crumbs = append(crumbs, crumb{Label: kindLabel(kind), Href: viewHref(view, path, server, query, "")})
	}

	verifiedAgo := ""
	var lastRunUnix int64
	if sc := d.scrubSnapshot(sess.Pubkey); !sc.LastRun.IsZero() {
		lastRunUnix = sc.LastRun.Unix()
		if sc.Verified {
			verifiedAgo = humanAgo(time.Since(sc.LastRun))
		}
	} else {
		// Cold overlay this session (fresh boot, a restart, or a new sign-in): the
		// view counts are /list estimates until a HEAD-verified scrub populates the
		// placement overlay. Kick one now, in the background, so simply opening your
		// library warms it within the scrub's runtime instead of waiting for the
		// periodic scrub's first tick. StartScrub is single-flight and a no-op
		// without a signer, so this fires at most once; the seal line live-updates
		// the counts when it finishes (lastRunUnix stays 0, so the poll picks it up).
		d.StartScrub(sess, false)
	}
	// The seal line polls this cheap change-check with its last-seen scrub time;
	// it 204s until a background scrub finishes later than that, then swaps in the
	// fresh counts, so a scrub's results appear without a manual reload and without
	// re-hydrating/signing while nothing changed. Carries the current view scope.
	sealPoll := "/seal-poll?since=" + strconv.FormatInt(lastRunUnix, 10)
	if s := scopeQuery(r); s != "" {
		sealPoll += "&" + s
	}
	prof := d.profileFor(sess)
	avatarVer := "0"
	if prof.Picture != "" {
		avatarVer = shortHash(prof.Picture)
	}
	npub, _ := nip19.EncodePublicKey(sess.Pubkey)
	// Federation peers are owner-managed; the private backup topology (peer names,
	// hosts, backup %) is shown only to the owner, never to other members.
	isOwner := d.cfg.IsOwner(sess.Pubkey)
	var navPeersList []navPeer
	peersPollHref := ""
	if isOwner {
		navPeersList = d.navPeers()
		peersPollHref = fmt.Sprintf("/peers-poll?v=%d", d.peerStatVersion())
	}
	// The sidebar Pinned badge counts only pins whose target still exists, matching
	// what the Pinned view renders (a dead pin to a deleted file/folder shows nothing).
	pinnedLive := 0
	for _, p := range pins {
		if p.Kind == "folder" {
			if folderByID(folderList, p.ID) != nil {
				pinnedLive++
			}
		} else if _, pub := typeBySha[p.ID]; pub || privateShas[p.ID] {
			pinnedLive++
		}
	}
	// Shared view (sharedView computed above): fetch the share rows for the main
	// pane and swap the crumb; the sidebar row lights via SharedActive.
	var shareRows []shareRow
	sharesPending := false
	if sharedView {
		shareRows = d.activeShareRows(sess.Pubkey)
		sharesPending = d.recipientsPending(sess.Pubkey)
		crumbs = []crumb{{Label: "Home", Href: "/"}, {Label: "Shared links", Here: true}}
	}
	reconnectPollHref := ""
	if signerReconnecting {
		reconnectPollHref = "/app/signer-status?back=" + url.QueryEscape(backURI)
	}
	data := libraryData{
		AcctNpub:           shortNpub(npub),
		AcctNpubFull:       npub,
		Flash:              d.takeFlash(w, r),
		CanUpload:          sess.CanUpload(),
		CanWrite:           sess.CanUpload() || d.cfg.IsMember(sess.Pubkey),
		BrowserSign:        usesBrowserSigner(sess),
		SignerReconnecting: signerReconnecting,
		ReconnectPollHref:  reconnectPollHref,
		Back:               backURI,
		ListView:           view == "list",
		IconsHref:          viewToggleHref("icons", path, server, query, kind),
		ListHref:           viewToggleHref("list", path, server, query, kind),
		AllFilesHref:       viewHref(view, "", "", "", ""),
		PrivateHref:        viewHref(view, "", "", "", privateKind),
		PrivateActive:      privateView,
		PinnedHref:         viewHref(view, "", "", "", pinnedKind),
		PinnedActive:       pinnedView,
		PinnedCount:        pinnedLive,
		SharedActive:       sharedView,
		SharedCount:        d.activeShareCount(sess.Pubkey),
		Shares:             shareRows,
		SharesPending:      sharesPending,
		UnindexedHref:      viewHref(view, "", "", "", unindexedKind),
		UnindexedActive:    unindexedView,
		UnindexedCount:     len(d.unindexedOf(r.Context(), sess)),
		NewFolderHref:      opHref("/folder/new", "", path, backURI),
		UploadHref:         "/upload-modal?" + url.Values{"path": {path}, "back": {backURI}}.Encode(),
		UploadTargets:      uploadOptsFor(d, sess, r),
		Kinds:              navKinds,
		Kind:               kind,
		Sort:               sortBy,
		SortLabel:          sortLabel(sortBy),
		Dir:                dir,
		SortOpts:           sortOpts,
		AscHref:            ascHref,
		DescHref:           descHref,
		Health:             viewHealthSummary,
		VerifiedAgo:        verifiedAgo,
		SealPollHref:       sealPoll,
		AvatarVer:          avatarVer,
		ProfileName:        prof.Name,
		Theme:              themeAttr(r),
		WallpaperSha:       prefs.Wallpaper,
		DurabilityHref:     durabilityHref(r),
		AtRoot:             atRoot,
		Query:              query,
		Path:               path,
		Server:             server,
		Crumbs:             crumbs,
		Folders:            navFolders,
		Servers:            navServers,
		Collapsed:          readSidebarCollapsed(r),
		Peers:              navPeersList,
		PeersPollHref:      peersPollHref,
		Items:              items,
		// The built-in store's blob count (matches the "This server" sidebar row).
		// NOTE: Stats() is the whole store across all members; when the members phase
		// lands, source this (and TotalBytes) from a per-member count instead so a
		// member's footer doesn't disclose the aggregate.
		FileCount:    localCount,
		PrivateCount: len(priv.Entries),
		TotalBytes:   humanBytes(localBytes),
		MoreHref:     moreHref,
		ClearHref:    clearHref,
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	// chrome=1: emit ONLY the out-of-band sidebar + seal-line (fresh counts), no
	// grid. Used after a surgical single-item delete, which removes its own row
	// via the main swap while these OOB fragments refresh the counts in place.
	if r.URL.Query().Get("chrome") == "1" {
		_ = d.library.ExecuteTemplate(w, "chrome-oob", data)
		return
	}
	if partial {
		// Just the next batch of cells + a fresh sentinel, to append in place.
		_ = d.library.ExecuteTemplate(w, "page", data)
		// A page-1 partial is an in-place GRID RESET (Clear / refreshGrid after a
		// delete), so also refresh the sidebar + seal-line counts out-of-band,
		// helm swaps them by id, leaving scroll intact. Infinite-scroll appends
		// (page ≥ 2) don't touch counts, so skip the OOB there.
		if page == 1 {
			_ = d.library.ExecuteTemplate(w, "chrome-oob", data)
		}
		return
	}
	_ = d.library.Execute(w, data)
}

// Connect signs in from the pasted id: a bunker:// URI (full signing). The NIP-07
// browser-extension path has its own handler. Networked, it discovers the user's servers.
func (d *Dashboard) Connect(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}
	id := strings.TrimSpace(r.PostFormValue("id"))
	if id == "" {
		d.serveSignIn(w, r, "Paste a bunker:// URI, or use Sign in with Nostr above.")
		return
	}
	var err error
	var tok string
	switch {
	case strings.HasPrefix(id, "bunker://") || strings.Contains(id, "@"):
		// Rate-limit + validate before dialing: /connect opens a websocket to the
		// URI's relay before membership is checked, so an unauthenticated caller
		// could otherwise use it as a blind internal port-scan / SSRF driver.
		if !d.signInThrottle.allow(d.clientIP(r), time.Now()) {
			err = fmt.Errorf("too many sign-in attempts; wait a moment and try again")
			break
		}
		if err = d.preflightBunker(id); err != nil {
			break
		}
		clientSK := nostr.GeneratePrivateKey()
		pool := nostr.NewSimplePool(context.Background())
		// Bound the handshake so a wrong relay or an unapproved request surfaces an error
		// instead of spinning up to request_timeout_sec (30 min by default).
		cctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		tok, err = d.sessions.ConnectBunker(cctx, clientSK, id, pool)
		cancel()
		if err != nil {
			// preflightBunker already validated the URI shape, so a failure here means the
			// signer or its relay didn't answer (offline, wrong relay, timed out, or not
			// approved). Replace the low-level library text with one actionable message.
			err = fmt.Errorf("couldn't reach your signer. Check the bunker URI and that your signer app is online and approved the request, then try again")
		}
	default:
		err = fmt.Errorf("paste a bunker:// URI, or use Sign in with Nostr above")
	}
	if err != nil {
		d.serveSignIn(w, r, err.Error())
		return
	}
	// Only a whitelisted member may hold a dashboard session. Each member gets
	// their own isolated space; the owner (auto-added to members) is the admin.
	sess := d.sessions.Session(tok)
	if sess == nil || !d.cfg.IsMember(sess.Pubkey) {
		d.sessions.Disconnect(tok)
		msg := "That key isn't a member of this instance."
		if d.cfg.MemberCount() == 0 {
			msg = "No members are set yet, add your npub to members (or owner_npub) in the config, then sign in."
		}
		d.serveSignIn(w, r, msg)
		return
	}
	d.setSessionCookie(w, r, tok)
	// Give discovery a moment to resolve relays/servers so the library lands
	// populated (reachable relays finish in ~1-2s; dead ones fall through).
	d.sessions.WaitDiscoveryFor(tok, 8*time.Second)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// Resync re-runs relay/server discovery for the current session.
func (d *Dashboard) Resync(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}
	sess := d.sessions.ForRequest(r)
	if sess == nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	d.mu.Lock()
	d.cache = map[string]hydrateEntry{} // drop cached folders/private too
	d.mu.Unlock()
	d.sessions.Resync(sess.Token, 8*time.Second)
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

// Logout clears the session. POST-only so a GET (<img src="/logout">) can't end
// the operator's session cross-site.
func (d *Dashboard) Logout(w http.ResponseWriter, r *http.Request) {
	if !requirePost(w, r) {
		return
	}
	if sess := d.sessions.ForRequest(r); sess != nil {
		d.forgetDriveKey(sess.Pubkey) // don't leave the unlocked drive key in memory
		d.forgetAppData(sess.Pubkey)  // nor the synced prefs/pins/names/marker caches
		// The drive key is gone, but the plaintext it produced (the decrypted private
		// list + public metadata in d.cache, and any legacy Bloom list) would otherwise
		// linger for the process lifetime, contradicting the key-forgetting above.
		d.invalidateCacheFor(sess.Pubkey)
		d.mu.Lock()
		delete(d.legacyCache, sess.Pubkey)
		d.mu.Unlock()
		d.sessions.Disconnect(sess.Token)
	}
	d.clearSessionCookie(w)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// serveJS serves an embedded script with a content ETag and cache-control:
// no-cache, so the browser revalidates on each load and picks up a changed asset
// immediately (a 304 when unchanged) instead of holding a stale copy for an hour.
func serveJS(w http.ResponseWriter, r *http.Request, content []byte) {
	sum := sha256.Sum256(content)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("content-type", "text/javascript; charset=utf-8")
	w.Header().Set("cache-control", "no-cache")
	w.Header().Set("etag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(content)
}

// ServeHelmJS serves the embedded helm.js hypermedia runtime.
func (d *Dashboard) ServeHelmJS(w http.ResponseWriter, r *http.Request) { serveJS(w, r, helmJS) }

// ServeHextJS serves the embedded hext.js NIP-07 signing companion (ES module).
func (d *Dashboard) ServeHextJS(w http.ResponseWriter, r *http.Request) { serveJS(w, r, hextJS) }

// ServeEnhanceJS serves the embedded enhance.js progressive-enhancement script
// (delegated listeners that replace inline on* handlers, so the CSP can forbid
// inline script).
func (d *Dashboard) ServeEnhanceJS(w http.ResponseWriter, r *http.Request) { serveJS(w, r, enhanceJS) }

// ServeSignerJS serves the embedded NIP-07 browser-signer poll loop.
func (d *Dashboard) ServeSignerJS(w http.ResponseWriter, r *http.Request) { serveJS(w, r, signerJS) }

// ServeVidthumbJS serves the embedded video-poster capture script (library only).
func (d *Dashboard) ServeVidthumbJS(w http.ResponseWriter, r *http.Request) {
	serveJS(w, r, vidthumbJS)
}

// Wrap composes the dashboard in front of the Blossom/relay handler.
func Wrap(relay http.Handler, d *Dashboard) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/helm.js", d.ServeHelmJS)
	mux.HandleFunc("/hext.js", d.ServeHextJS)
	mux.HandleFunc("/enhance.js", d.ServeEnhanceJS)
	mux.HandleFunc("/signer.js", d.ServeSignerJS)
	mux.HandleFunc("/vidthumb.js", d.ServeVidthumbJS)
	mux.HandleFunc("/connect", d.Connect)
	mux.HandleFunc("/nip07", d.NIP07Challenge)
	mux.HandleFunc("/nip07/verify", d.NIP07Verify)
	mux.HandleFunc("/logout", d.Logout)
	// Public (no session cookie): assets, sign-in, logout, favicon, "/" (which
	// decides sign-in vs library itself), and the modal-clear blank.
	mux.HandleFunc("/favicon.svg", d.Favicon)
	mux.HandleFunc("/favicon.ico", d.Favicon)
	mux.HandleFunc("/banner", d.Banner) // public: the sign-in card's banner strip
	mux.HandleFunc("/icon", d.Icon)     // public: this instance's icon (NIP-11, sign-in)
	mux.HandleFunc("/blank", d.Blank)

	// Protected: every data/settings/mutation route requires a valid session
	// cookie (d.authed). This is the per-request auth gate that makes public
	// deployment safe, reaching the port is not, by itself, authentication.
	mux.HandleFunc("/settings", d.authed(d.ServeSettings))
	mux.HandleFunc("/settings/durability-mini", d.authed(d.SettingsDurabilityMini))
	mux.HandleFunc("/settings/durability", d.authed(d.SetRedundancy))
	mux.HandleFunc("/settings/scrub-interval", d.authed(d.SetScrubInterval))
	mux.HandleFunc("/settings/public-reads", d.authed(d.SetPublicReads))
	mux.HandleFunc("/settings/sharing", d.authed(d.SetSharing))
	mux.HandleFunc("/settings/share-defaults", d.authed(d.SetShareDefaults))
	mux.HandleFunc("/settings/theme", d.authed(d.SetTheme))
	mux.HandleFunc("/settings/layout", d.authed(d.SetLayout))
	mux.HandleFunc("/settings/appdata-sync", d.authed(d.SetAppdataSync))
	mux.HandleFunc("/settings/uploads", d.authed(d.SetUploads))
	mux.HandleFunc("/settings/clear-thumbs", d.authed(d.ClearThumbCache))
	mux.HandleFunc("/settings/servers", d.authed(d.EditServers))
	mux.HandleFunc("/settings/server-name", d.authed(d.EditServerName))
	mux.HandleFunc("/settings/relays", d.authed(d.EditRelays))
	mux.HandleFunc("/settings/peers", d.authed(d.EditPeers))
	mux.HandleFunc("/peers-poll", d.authed(d.PeersPoll))
	mux.HandleFunc("/peer-modal", d.authed(d.ServePeerModal))
	mux.HandleFunc("/member-modal", d.authed(d.ServeMemberModal))
	mux.HandleFunc("/settings/members-add", d.authed(d.MembersAdd))
	mux.HandleFunc("/settings/members-edit", d.authed(d.MembersEdit))
	mux.HandleFunc("/settings/members-remove", d.authed(d.MembersRemove))
	mux.HandleFunc("/app/resync", d.authed(d.Resync))
	mux.HandleFunc("/app/upload", d.authed(d.Upload))
	mux.HandleFunc("/app/delete", d.authed(d.Delete))
	mux.HandleFunc("/app/private-delete", d.authed(d.DeletePrivate))
	mux.HandleFunc("/app/mirror", d.authed(d.Mirror))
	mux.HandleFunc("/copy", d.authed(d.Copy))
	mux.HandleFunc("/app/rename", d.authed(d.RenameApply))
	mux.HandleFunc("/app/move", d.authed(d.MoveApply))
	mux.HandleFunc("/app/folder-new", d.authed(d.NewFolderApply))
	mux.HandleFunc("/app/folder-delete", d.authed(d.DeleteFolder))
	mux.HandleFunc("/app/folder-move", d.authed(d.MoveFolderApply))
	mux.HandleFunc("/app/folder-merge", d.authed(d.MergeFolderApply))
	mux.HandleFunc("/app/folder-rename", d.authed(d.RenameFolderApply))
	mux.HandleFunc("/app/folder-style", d.authed(d.SetFolderStyle))
	mux.HandleFunc("/folder/customize", d.authed(d.CustomizeFolder))
	mux.HandleFunc("/app/folder-zip", d.authed(d.FolderZip))
	mux.HandleFunc("/rename", d.authed(d.Rename))
	mux.HandleFunc("/move", d.authed(d.Move))
	mux.HandleFunc("/upload-modal", d.authed(d.UploadModal))
	mux.HandleFunc("/textview", d.authed(d.TextView))
	mux.HandleFunc("/folder/new", d.authed(d.NewFolder))
	mux.HandleFunc("/folder/move", d.authed(d.MoveFolder))
	mux.HandleFunc("/folder/merge", d.authed(d.MergeFolder))
	mux.HandleFunc("/folder/rename", d.authed(d.RenameFolder))
	mux.HandleFunc("/wallpaper", d.authed(d.Wallpaper))
	mux.HandleFunc("/app/wallpaper", d.authed(d.SetWallpaper))
	mux.HandleFunc("/app/wallpaper-clear", d.authed(d.ClearWallpaper))
	mux.HandleFunc("/durability", d.authed(d.Durability))
	mux.HandleFunc("/seal-poll", d.authed(d.SealPoll))
	mux.HandleFunc("/app/repair", d.authed(d.Repair))
	mux.HandleFunc("/migrate-private", d.authed(d.MigratePrivate))
	mux.HandleFunc("/app/migrate-private", d.authed(d.MigratePrivateRun))
	mux.HandleFunc("/app/migrate-unlock", d.authed(d.MigrateUnlock))
	mux.HandleFunc("/app/migrate-mark", d.authed(d.MigrateMark))
	mux.HandleFunc("/app/drive-reset", d.authed(d.DriveReset))
	mux.HandleFunc("/app/pin", d.authed(d.TogglePin))
	mux.HandleFunc("/app/adopt", d.authed(d.AdoptUnindexed))
	mux.HandleFunc("/app/private-blob", d.authed(d.PrivateBlob))
	mux.HandleFunc("/thumb", d.authed(d.Thumb))
	mux.HandleFunc("/thumb-put", d.authed(d.ThumbPut))
	mux.HandleFunc("/share", d.authed(d.Share))
	mux.HandleFunc("/folder/share", d.authed(d.ShareFolder))
	mux.HandleFunc("/app/folder-share", d.authed(d.CreateFolderShare))
	mux.HandleFunc("/app/folder-share-policy", d.authed(d.SetFolderSharePolicy))
	mux.HandleFunc("/app/share", d.authed(d.CreateShare))
	mux.HandleFunc("/app/share-revoke", d.authed(d.RevokeShare))
	mux.HandleFunc("/shares", d.authed(d.ManageShares))
	mux.HandleFunc("/shares/poll", d.authed(d.ManageSharesPoll))
	mux.HandleFunc("/help", d.authed(d.ServeHelp))
	// Public: the recipient of a share link has no session; the id is the capability.
	mux.HandleFunc("/s/", d.ShareRoute)
	mux.HandleFunc("/avatar", d.authed(d.Avatar))
	mux.HandleFunc("/app/bulk-delete", d.authed(d.BulkDelete))
	mux.HandleFunc("/app/bulk-copy", d.authed(d.BulkCopy))
	mux.HandleFunc("/app/bulk-copy-run", d.authed(d.BulkCopyRun))
	mux.HandleFunc("/app/bulk-move", d.authed(d.BulkMove))
	mux.HandleFunc("/app/bulk-move-run", d.authed(d.BulkMoveRun))
	mux.HandleFunc("/app/bulk-download", d.authed(d.BulkDownload))
	mux.HandleFunc("/app/bulk-zip", d.authed(d.BulkZip))
	mux.HandleFunc("/blob", d.authed(d.Blob))
	mux.HandleFunc("/view", d.authed(d.View))
	mux.HandleFunc("/download", d.authed(d.Download))
	mux.HandleFunc("/app/signer-status", d.authed(d.SignerStatus))
	mux.HandleFunc("/app/sign-poll", d.authed(d.SignPoll))
	mux.HandleFunc("/app/sign-result", d.authed(d.SignResult))
	blossom := d.blossomGuard(relay)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// GET "/" is the dashboard by default. Only hand it to the relay for the
		// two things a Blossom/Nostr client does at the root: a websocket upgrade
		// or a NIP-11 (application/nostr+json) request. Note: helm.js's boosted
		// navigation does NOT send Accept: text/html, so we must not gate on it.
		if r.URL.Path == "/" && r.Method == http.MethodGet && !isWebsocket(r) {
			if wantsNostr(r) {
				// Serve our own NIP-11 doc rather than khatru's: go-nostr's info struct has
				// no omitempty, so khatru would emit empty pubkey/contact/icon/banner that
				// fail NIP-11 validators (nostr.watch). Ours omits what isn't set.
				d.serveRelayInfo(w, r)
				return
			}
			d.ServeIndex(w, r)
			return
		}
		blossom.ServeHTTP(w, r)
	})
	return accessLog(securityHeaders(d.hostGuard(csrfGuard(gzipMiddleware(mux)))))
}

// accessLog times every request and logs the slow ones, so a "loading forever"
// on prod can be pinned to hanami (a slow render logs here) vs. the client/proxy
// (nothing logs; hanami answered fast). The long-poll endpoints are skipped
// since they block on purpose. Temporary diagnostic.
func accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		dur := time.Since(start)
		switch r.URL.Path {
		case "/app/sign-poll", "/seal-poll":
			return // intentionally long-lived
		}
		if dur > 400*time.Millisecond {
			log.Printf("slow-request: %s %s took %s", r.Method, r.URL.Path, dur.Round(time.Millisecond))
		}
	})
}

// blossomGuard wraps the built-in Blossom surface (the content-addressed
// endpoints khatru serves: GET/HEAD /<sha>, PUT /upload, /list, DELETE, …) with
// the production protections khatru's handlers lack. It is applied only to that
// surface, never the cookie-authed dashboard routes:
//   - CORS (BUD-01) so browser Blossom clients can fetch cross-origin; no
//     credentials, so the wildcard origin stays safe.
//   - An upload size cap enforced BEFORE khatru allocates the client-declared
//     Content-Length (khatru does `make([]byte, …, size)` pre-auth, so a spoofed
//     Content-Length would otherwise OOM the server).
//   - Owns the inbound /mirror endpoint (BUD-04): khatru's handler fetches the
//     given URL unguarded and gates membership only afterward (a pre-gate SSRF),
//     so we route PUT /mirror to MirrorInbound, which verifies auth, gates to a
//     member first, then does an SSRF-guarded, size-bounded, hash-verified store.
func (d *Dashboard) blossomGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Allow-Methods", "GET, HEAD, PUT, DELETE, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Content-Length, X-Content-Type, X-SHA-256")
		h.Set("Access-Control-Expose-Headers", "Sunset")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path == "/mirror" {
			// hanami owns /mirror (BUD-04): khatru's handler fetches the client URL
			// unguarded and gates membership only afterward (a pre-gate SSRF), so we
			// never hand it through. MirrorInbound does auth → member gate → guarded,
			// bounded fetch → hash-verify → quota'd store, in that safe order.
			if r.Method == http.MethodPut {
				d.MirrorInbound(w, r)
			} else {
				h.Set("X-Reason", "mirror accepts PUT")
				http.Error(w, "mirror accepts PUT", http.StatusMethodNotAllowed)
			}
			return
		}
		if r.URL.Path == "/peer/events" {
			// Durable drive-event backup between peers (node-key authed). GET serves an
			// owner's events for a restore/diff, POST accepts a backup batch.
			d.PeerEvents(w, r)
			return
		}
		isIngest := r.Method == http.MethodPut && (r.URL.Path == "/upload" || r.URL.Path == "/media")
		if isIngest && d.cfg.MaxBlobSize > 0 {
			if r.ContentLength > d.cfg.MaxBlobSize {
				h.Set("X-Reason", "blob exceeds the server's max size")
				http.Error(w, "blob exceeds the server's max size", http.StatusRequestEntityTooLarge)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, d.cfg.MaxBlobSize)
		}
		// Bound concurrent ingestions: each buffers a whole blob to hash it. Acquired
		// after the size pre-check so an oversize reject never holds a slot. A client
		// that gives up while queued cancels its context and takes nothing.
		if isIngest {
			if !d.ingest.acquire(r.Context()) {
				return
			}
			defer d.ingest.release()
		}
		// Raw blob reads (GET/HEAD /<sha>): khatru serves the stored content-type
		// inline, so wrap the writer to force scriptable types to a download (stored
		// XSS defense), and gate HEAD the same way GET is when public reads are off
		// (khatru's HEAD handler ignores the RejectGet hook, leaking existence/size/
		// type as an unauthenticated oracle otherwise).
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && isBlobPath(r.URL.Path) {
			if r.Method == http.MethodHead && !d.cfg.AllowPublicReadsNow() && !d.wireMemberAuthed(r) {
				h.Set("X-Reason", "authorization required")
				http.Error(w, "authorization required", http.StatusUnauthorized)
				return
			}
			w = &safeBlobWriter{ResponseWriter: w}
		}
		next.ServeHTTP(w, r)
	})
}

func wantsNostr(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/nostr+json")
}

// imageAsset is a resolved icon/banner: the bytes to serve and their sniffed content-type.
type imageAsset struct {
	bytes []byte
	ctype string
}

// embeddedAsset wraps embedded image bytes with a sniffed content-type (http.DetectContentType
// handles png/jpeg/gif, so the type isn't trusted from a filename).
func embeddedAsset(b []byte) imageAsset {
	return imageAsset{bytes: b, ctype: http.DetectContentType(b)}
}

// serve writes the asset with a long cache lifetime. Public and pre-auth (the sign-in page
// and NIP-11 consumers fetch these before signing in).
func (a imageAsset) serve(w http.ResponseWriter, r *http.Request) {
	if len(a.bytes) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", a.ctype)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(a.bytes)
}

// Banner serves this instance's banner from our own origin so the sign-in card can show it
// under the strict img-src 'self' CSP without allowing external images. Icon likewise backs
// the NIP-11 icon. Both come from embedded bytes (or an operator override), so there's no
// network fetch in the request path.
func (d *Dashboard) Banner(w http.ResponseWriter, r *http.Request) { d.banner.serve(w, r) }
func (d *Dashboard) Icon(w http.ResponseWriter, r *http.Request)   { d.icon.serve(w, r) }

// Default NIP-11 branding image URLs, CDN-hosted so relay-directory crawlers fetch them from
// the CDN rather than the operator's own server (that was the point of not self-hosting the
// public relay doc's images). Overridable per instance via nip11_icon_url / nip11_banner_url.
const (
	defaultNip11Icon   = "https://i.nostr.build/jscNN7xr4b3g6zmy.png"
	defaultNip11Banner = "https://i.nostr.build/WgxUAFV1NtmC9HnT.jpg"
)

// relayInfo is hanami's NIP-11 relay information document. Unlike go-nostr's nip11 struct,
// the optional fields carry omitempty, so an unset pubkey/contact/icon/banner is ABSENT
// (valid) rather than an empty string (which NIP-11 validators reject).
type relayInfo struct {
	Name          string `json:"name"`
	Description   string `json:"description"`
	PubKey        string `json:"pubkey,omitempty"`
	Contact       string `json:"contact,omitempty"`
	SupportedNIPs []int  `json:"supported_nips"`
	Software      string `json:"software"`
	Version       string `json:"version"`
	Icon          string `json:"icon,omitempty"`
	Banner        string `json:"banner,omitempty"`
}

// serveRelayInfo answers a NIP-11 request (GET / with Accept: application/nostr+json). The
// pubkey is the owner's HEX key (validators reject an npub or an empty string) and the
// version tracks appVersion, so it updates automatically on every release bump.
func (d *Dashboard) serveRelayInfo(w http.ResponseWriter, r *http.Request) {
	owner, _ := d.cfg.OwnerPubkey() // hex; "" (omitted) if no owner is configured
	// icon/banner point at a CDN by DEFAULT, not at this instance: the NIP-11 doc is polled
	// by relay-directory crawlers (nostr.watch, clients), so self-hosting them would put that
	// traffic on the operator's own server. Operators who want their own branding here (or who
	// don't mind the traffic and want to point at their /icon) set nip11_icon_url / _banner_url.
	icon, banner := defaultNip11Icon, defaultNip11Banner
	if d.cfg.Nip11IconURL != "" {
		icon = d.cfg.Nip11IconURL
	}
	if d.cfg.Nip11BannerURL != "" {
		banner = d.cfg.Nip11BannerURL
	}
	info := relayInfo{
		Name:        "hanami",
		Description: "Your own encrypted drive on Nostr + Blossom, self-hosted and shareable with people you trust.",
		PubKey:      owner,
		// hanami's fixed relay feature set (kept in sync with the khatru/blossom surface):
		// NIP-01 base, 11 this doc, 40 expiration, 42 auth, 70 protected, 86 management.
		SupportedNIPs: []int{1, 11, 40, 42, 70, 86},
		Software:      "https://github.com/Letdown2491/hanami",
		Version:       appVersion,
		Icon:          icon,
		Banner:        banner,
	}
	w.Header().Set("Content-Type", "application/nostr+json")
	w.Header().Set("Access-Control-Allow-Origin", "*") // NIP-11 is public, non-credentialed
	_ = json.NewEncoder(w).Encode(info)
}

func isWebsocket(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func short(sha string) string {
	if len(sha) <= 14 {
		return sha
	}
	return sha[:12] + "…"
}

func shortNpub(npub string) string {
	if len(npub) <= 16 {
		return npub
	}
	return npub[:10] + "…" + npub[len(npub)-4:]
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// humanBytes formats a byte count with decimal SI units (kB/MB/GB/…), so the
// numbers match what macOS, Android, and drive labels show (1 MB = 1e6 bytes),
// not the binary IEC units. Quota inputs are decimal GB to match.
func humanBytes(n int64) string {
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "kMGTPE"[exp])
}
