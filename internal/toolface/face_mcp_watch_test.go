package toolface

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// testWatchInterval is the retry delay these tests give the watch after a
// failed read (production doubles from roleRetryFirst), and the step quietFor
// samples at.
const testWatchInterval = 20 * time.Millisecond

// quietWindow is how long a test watches for reads that must not happen, and
// promptBound how soon a role write must reach a listening client.
const (
	quietWindow = 300 * time.Millisecond
	promptBound = time.Second
)

// watchedRole is a role and a revision token the test edits, counting every
// read of each, so a test can say exactly what the watch read and when. Every
// write raises changes, the way the Palace raises its agents subscribers.
type watchedRole struct {
	narrowed   atomic.Bool
	token      atomic.Pointer[string]
	roleReads  atomic.Int64
	tokenReads atomic.Int64
	changes    statewatch.Hub
}

// touch is a write to the role's store that leaves the role's tools as they are.
func (w *watchedRole) touch(token string) {
	w.token.Store(&token)
	w.changes.WakeAll()
}

// edit narrows the role to notify.
func (w *watchedRole) edit(token string) {
	w.narrowed.Store(true)
	w.touch(token)
}

func (w *watchedRole) roleTools(_ context.Context, role string, registry *tools.Registry) (*tools.AdmittedTools, error) {
	w.roleReads.Add(1)
	if w.narrowed.Load() {
		return tools.ResolveAdmitted(role, []string{"notify"}, registry.Definitions())
	}
	return tools.AdmitEverything(role), nil
}

func (w *watchedRole) revision(_ context.Context, _ string) (string, error) {
	w.tokenReads.Add(1)
	return *w.token.Load(), nil
}

// newWatchedFace serves alpha and notify for a role the test controls; with
// revision false it is given no revision reader and the watch reads the role.
func newWatchedFace(logs *syncBuffer, role *watchedRole, revision bool) *Server {
	initial := "agents-rev-1"
	role.token.Store(&initial)
	face := seam.FaceConfig{ID: "watch-face", Label: "watch-face", Families: []string{"alpha", "notify"}}
	opts := Options{Name: "gormlin-palace", Version: "test", Label: face.Identity(), FaceID: face.ID,
		Registry: faceRegistry(fakeFamily{name: "alpha"}, notifyFamily), Policy: NewPolicy(face, face.Families),
		ReadPermissionTier: fullPermissionTierReader(), Role: testRole, Families: face.Families,
		RoleTools: role.roleTools, Log: logs.logger(),
		RoleChanges: func(string) *statewatch.Signal { return role.changes.Subscribe() }}
	if revision {
		opts.RoleRevision = role.revision
	}
	s := New(opts)
	s.watch.retry = statewatch.Backoff{First: testWatchInterval, Max: testWatchInterval}
	return s
}

// quietFor watches the counters for d and fails at the first read. It observes
// an absence, so it has to wait; each test pairs it with a positive control
// showing a read appears at once when a client connects or the role is written.
func quietFor(t *testing.T, d time.Duration, what string, counters ...*atomic.Int64) {
	t.Helper()
	start := make([]int64, len(counters))
	for i, counter := range counters {
		start[i] = counter.Load()
	}
	for deadline := time.Now().Add(d); time.Now().Before(deadline); time.Sleep(testWatchInterval / 4) {
		for i, counter := range counters {
			if got := counter.Load(); got != start[i] {
				t.Fatalf("%s: a counter moved from %d to %d", what, start[i], got)
			}
		}
	}
}

// requestRecords counts the tools/list and tools/call requests the face served.
func requestRecords(logs *syncBuffer) int {
	count := 0
	for _, record := range logs.records("mcp request") {
		if record["method"] == methodToolsList || record["method"] == methodToolsCall {
			count++
		}
	}
	return count
}

// P4: a client holding a listen stream is told about a role edit without
// sending any request. The watch reads once when the client connects, then only
// when the role's store is written: a listening client with no change costs no
// reads, and while no stream is open the watch reads nothing, even on a write.
func TestWatch_RoleEditReachesAnIdleListeningClient(t *testing.T) {
	for _, revision := range []bool{true, false} {
		name := map[bool]string{true: "revision_token", false: "role_fallback"}[revision]
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			logs, role := &syncBuffer{}, &watchedRole{}
			s := newWatchedFace(logs, role, revision)
			listening := startFace(t, s)

			role.touch("agents-rev-0")
			quietFor(t, quietWindow, "no client was connected, yet the watch read", &role.tokenReads, &role.roleReads, &s.watch.reads)

			notified := make(chan struct{}, 8)
			session := connect(t, listening.Address, "", &mcp.ClientOptions{
				ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { notified <- struct{}{} }}, newRecorder())
			eventually(t, func() bool { return s.watch.open() == 1 }, "the client never opened its listen stream")
			if list, err := session.ListTools(ctx, nil); err != nil || !slices.Equal(toolNames(list), []string{"alpha", "notify"}) {
				t.Fatalf("first list: %v %v", list, err)
			}
			// Positive control: the watch reads once when the client connects.
			eventually(t, func() bool { return s.watch.reads.Load() == 1 }, "the watch did not read when the client connected")
			quietFor(t, quietWindow, "a client listened and nothing changed, yet the watch read", &role.tokenReads, &role.roleReads, &s.watch.reads)
			for len(notified) > 0 {
				<-notified
			}

			if revision {
				// A write that leaves the role alone moves the token: one watch read,
				// one role read, nothing told to the client.
				readsBefore, roleBefore := s.watch.reads.Load(), role.roleReads.Load()
				role.touch("agents-rev-1b")
				eventually(t, func() bool { return s.watch.reads.Load() == readsBefore+1 }, "a store write did not wake the watch")
				quietFor(t, quietWindow, "the watch read again after one write", &s.watch.reads)
				if got := role.roleReads.Load() - roleBefore; got != 1 || len(notified) != 0 {
					t.Fatalf("an unrelated write cost %d role reads and %d notifications, want 1 and 0", got, len(notified))
				}
			}

			requestsBefore := requestRecords(logs)
			editedAt := time.Now()
			role.edit("agents-rev-2")
			within(t, notified, "the listening client was not told the role's tools changed")
			latency := time.Since(editedAt)
			if latency > promptBound {
				t.Fatalf("the role edit took %v to reach the client; the bound is %v", latency, promptBound)
			}
			if got := requestRecords(logs); got != requestsBefore {
				t.Fatalf("the client sent %d list/call requests before it was told; the watch should need none", got-requestsBefore)
			}
			receipt := logs.waitRecord(t, "tool face tool set reconciled", map[string]any{"trigger": "watch",
				"removed": "[alpha]", "role": testRole, "face": "watch-face", "receipt": true, "level": "INFO"})
			if list, err := session.ListTools(ctx, nil); err != nil || !slices.Equal(toolNames(list), []string{"notify"}) {
				t.Fatalf("re-list after the edit: %v %v", list, err)
			}
			readsAfterEdit := s.watch.reads.Load()
			quietFor(t, quietWindow, "the watch kept reading after the edit was told", &role.tokenReads, &s.watch.reads)

			_ = session.Close()
			eventually(t, func() bool { return s.watch.open() == 0 }, "the listen stream did not close with the session")
			logs.waitRecord(t, "tool face role watch idle: no client listens", nil)
			role.touch("agents-rev-3")
			quietFor(t, quietWindow, "the last client left, yet a write made the watch read", &role.tokenReads, &role.roleReads, &s.watch.reads)
			t.Logf("edit reached the client in %v (bound %v); watch reads %d (after the edit %d), token reads %d, role reads %d; receipt %v",
				latency, promptBound, s.watch.reads.Load(), readsAfterEdit, role.tokenReads.Load(), role.roleReads.Load(), receipt)
		})
	}
}

// Stop ends the watch promptly even while it is inside a read, and the watch
// goroutine has ended by the time Stop returns.
func TestWatch_StopIsPromptWithTheWatchRunning(t *testing.T) {
	logs, role := &syncBuffer{}, &watchedRole{}
	s := newWatchedFace(logs, role, true)
	inRead := make(chan struct{}, 1)
	s.opts.RoleRevision = func(ctx context.Context, _ string) (string, error) {
		select {
		case inRead <- struct{}{}:
		default:
		}
		<-ctx.Done() // a read that never finishes on its own
		return "", ctx.Err()
	}
	listening, err := s.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	connect(t, listening.Address, "", &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) {}}, newRecorder())
	within(t, inRead, "the watch never started a read")

	started := time.Now()
	listening.Stop()
	elapsed := time.Since(started)
	if elapsed > time.Second {
		t.Fatalf("Stop with the watch inside a read took %v; the bound is %v", elapsed, bindShutdownTimeout)
	}
	// Written by the watch goroutine just before it ends; Stop waits for that.
	if len(logs.records("tool face role watch stopped")) != 1 {
		t.Fatalf("Stop returned before the watch goroutine ended:\n%s", logs.String())
	}
	if failures := logs.records("tool face could not resolve its role's tools"); len(failures) != 0 {
		t.Fatalf("a read cancelled by Stop was recorded as a role failure: %v", failures)
	}
	readsAtStop := s.watch.reads.Load()
	quietFor(t, 10*testWatchInterval, "the watch read after Stop", &s.watch.reads)
	t.Logf("Stop returned in %v with the watch inside a read; watch reads at stop %d", elapsed, readsAtStop)
}
