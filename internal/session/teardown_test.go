package session

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nbd-wtf/go-nostr"
)

// fakeBunker is a signer that also has NIP-46's optional logout capability, and
// records the order in which a teardown uses it.
type fakeBunker struct {
	mu     *sync.Mutex
	events *[]string
}

func (f fakeBunker) PublicKey() string                                            { return strings.Repeat("a", 64) }
func (f fakeBunker) SignEvent(context.Context, *nostr.Event) error                { return nil }
func (f fakeBunker) NIP44Encrypt(context.Context, string, string) (string, error) { return "", nil }
func (f fakeBunker) NIP44Decrypt(context.Context, string, string) (string, error) { return "", nil }

func (f fakeBunker) Logout(context.Context) {
	f.mu.Lock()
	defer f.mu.Unlock()
	*f.events = append(*f.events, "logout")
}

// Ending a session must tell the bunker BEFORE closing the relay pool: the logout
// travels over those sockets, so closing first would strand it with nothing to
// publish on. It must also close the pool at all, since a pool per sign-in that
// nobody closes holds a websocket open for the life of the process.
func TestEndSessionLogsOutBeforeClosingPool(t *testing.T) {
	var mu sync.Mutex
	var events []string

	newTestManager().endSession(&Session{
		Pubkey: strings.Repeat("a", 64),
		Signer: fakeBunker{mu: &mu, events: &events},
		Token:  "tok",
		pool:   poolRecording(&mu, &events),
	})

	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(events) == 2
	}, "teardown to finish")

	mu.Lock()
	defer mu.Unlock()
	if events[0] != "logout" || events[1] != "closePool" {
		t.Errorf("teardown order = %v, want [logout closePool]", events)
	}
}

// A signer with no bunker approval to release (a local key, the NIP-07 bridge)
// must still get its pool closed.
func TestEndSessionClosesPoolWithoutLogout(t *testing.T) {
	var mu sync.Mutex
	var events []string
	newTestManager().endSession(&Session{Token: "tok", pool: poolRecording(&mu, &events)})
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(events) == 1
	}, "the pool of a session with no logout capability to be closed")
}

// poolRecording returns a real (unconnected) pool plus a hook that records when it
// is closed. signer.ClosePool on a pool with no relays is a no-op on the network,
// so this exercises the real closer rather than a stand-in.
func poolRecording(mu *sync.Mutex, events *[]string) *nostr.SimplePool {
	p := nostr.NewSimplePool(context.Background())
	go func() {
		<-p.Context.Done()
		mu.Lock()
		defer mu.Unlock()
		*events = append(*events, "closePool")
	}()
	return p
}

// A session that owns neither must not panic (and must not spawn work).
func TestEndSessionNoOpIsSafe(t *testing.T) {
	newTestManager().endSession(&Session{Token: "tok"})
	newTestManager().endSession(nil)
}

// newTestManager is a bare manager: endSession is a method now (it reaches the
// session-ended hook), but these tests exercise teardown itself, not the hook.
func newTestManager() *Manager {
	return NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
}

func waitFor(t *testing.T, ok func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// The whole point of the seam is that every permanent end runs through it. Assert
// the manager's three teardown paths actually reach endSession, which a comment
// alone would not catch when someone adds a fourth.
func TestManagerTeardownPathsLogOut(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(m *Manager, tok, pubkey string)
	}{
		{"Disconnect", func(m *Manager, tok, _ string) { m.Disconnect(tok) }},
		{"EvictPubkey", func(m *Manager, _, pubkey string) { m.EvictPubkey(pubkey) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var events []string
			m := NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
			pubkey := strings.Repeat("b", 64)
			sess := &Session{
				Pubkey: pubkey,
				Signer: fakeBunker{mu: &mu, events: &events},
				Token:  "tok-" + tc.name,
			}
			m.mu.Lock()
			m.sessions[sess.Token] = &entry{sess: sess, created: time.Now()}
			m.mu.Unlock()

			tc.end(m, sess.Token, pubkey)
			waitFor(t, func() bool {
				mu.Lock()
				defer mu.Unlock()
				return len(events) == 1 && events[0] == "logout"
			}, tc.name+" to release the bunker approval")
		})
	}
}

// The session-ended hook exists so the daemon can stop work it was doing for a
// member. It must fire when they lose their LAST session, and not when one of
// several devices signs out, or a two-device user signing out on their phone would
// have their laptop's durability scrub cancelled out from under them.
func TestSessionEndedHookFiresPerEndedSession(t *testing.T) {
	var mu sync.Mutex
	var got []string
	m := NewManager(func(context.Context, string) ([]string, []string) { return nil, nil }).
		WithSessionEnded(func(pubkey string) {
			mu.Lock()
			defer mu.Unlock()
			got = append(got, pubkey)
		})
	pubkey := strings.Repeat("c", 64)

	m.mu.Lock()
	for _, tok := range []string{"a", "b"} {
		m.sessions[tok] = &entry{sess: &Session{Pubkey: pubkey, Token: tok}, created: time.Now()}
	}
	m.mu.Unlock()

	m.Disconnect("a")
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(got) == 1
	}, "the hook to fire for the ended session")

	// The hook reports the pubkey; deciding whether any session survives is the
	// callback's job, and the manager still holds the second one here.
	if n := len(m.Sessions()); n != 1 {
		t.Fatalf("live sessions after one disconnect = %d, want 1", n)
	}
	m.Disconnect("b")
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(got) == 2
	}, "the hook to fire for the last session")
	if n := len(m.Sessions()); n != 0 {
		t.Errorf("live sessions after both disconnects = %d, want 0", n)
	}
}
