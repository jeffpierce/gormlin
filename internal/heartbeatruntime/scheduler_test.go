package heartbeatruntime

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type claimLog struct {
	mu     sync.Mutex
	passes int
	claims map[seam.OpaqueID]time.Time
}

func (c *claimLog) read() (int, map[seam.OpaqueID]time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[seam.OpaqueID]time.Time, len(c.claims))
	for k, v := range c.claims {
		out[k] = v
	}
	return c.passes, out
}

// startScheduler runs the real scheduler loop over a real schedule store. The
// claim step is the store's own ClaimDue for every due schedule, recorded with
// the moment it ran; the conversation side is not involved.
func startScheduler(t *testing.T) (*heartbeat.Store, seam.OpaqueID, *claimLog) {
	t.Helper()
	old := schedulerGap
	schedulerGap = 10 * time.Millisecond
	t.Cleanup(func() { schedulerGap = old })
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := heartbeat.NewStore(h, slog.New(slog.NewTextHandler(io.Discard, nil)))
	principal := seam.OpaqueID("principal-1")
	ctx, cancel := context.WithCancel(context.Background())
	log := &claimLog{claims: map[seam.OpaqueID]time.Time{}}
	s := &Service{Config: Config{Store: store, Endpoint: seam.SurfaceEndpoint{PrincipalID: principal}, Lifetime: ctx,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}, cancel: cancel, done: make(chan struct{}), ownership: make(chan struct{}, 1)}
	s.claimPass = func(now time.Time) {
		log.mu.Lock()
		log.passes++
		log.mu.Unlock()
		page, err := store.List(ctx, principal, "", 100)
		if err != nil {
			t.Errorf("list: %v", err)
			return
		}
		for _, item := range page.Schedules {
			if !item.Enabled || item.NextDueAt.After(now) {
				continue
			}
			claim := seam.HeartbeatScheduleClaim{CommandID: heartbeat.StableClaimCommandID(item.ScheduleID, item.Revision, item.LastDueSequence+1),
				ScheduleID: item.ScheduleID, ExpectedRevision: item.Revision, Now: now, CurrentDestination: item.Destination, QualifiedConfigRevision: 1}
			if result, err := store.ClaimDue(ctx, principal, claim); err == nil && result.Claimed {
				log.mu.Lock()
				log.claims[item.ScheduleID] = time.Now()
				log.mu.Unlock()
			}
		}
	}
	go s.loop()
	t.Cleanup(func() { _ = s.Close() })
	return store, principal, log
}

func createSchedule(t *testing.T, store *heartbeat.Store, principal seam.OpaqueID, due time.Time) seam.OpaqueID {
	t.Helper()
	agent := seam.OpaqueID("agent-1")
	created, err := store.Create(context.Background(), principal, seam.HeartbeatScheduleCreate{CommandID: seam.NewOpaqueID(), StandingAgentID: agent,
		Destination:            seam.ConversationCoordinate{ConversationID: "conversation-1", StandingAgentID: agent, HeadID: "head-1"},
		ExpectedConfigRevision: 1, IntervalSeconds: 3600, Prompt: seam.TextContent("check in"), Enabled: true, FirstDueAt: due})
	if err != nil {
		t.Fatalf("create schedule: %v", err)
	}
	return created.ScheduleID
}

func waitClaim(t *testing.T, log *claimLog, id seam.OpaqueID, within time.Duration) time.Time {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		if _, claims := log.read(); !claims[id].IsZero() {
			return claims[id]
		}
		if time.Now().After(deadline) {
			t.Fatalf("schedule %s was not claimed within %s", id, within)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSchedulerFiresAtTheDueTimeWithNoOtherEvent(t *testing.T) {
	store, principal, log := startScheduler(t)
	due := time.Now().Add(400 * time.Millisecond)
	id := createSchedule(t, store, principal, due)
	time.Sleep(150 * time.Millisecond)
	before, claims := log.read()
	if !claims[id].IsZero() {
		t.Fatal("the schedule was claimed before it was due")
	}
	claimed := waitClaim(t, log, id, 2*time.Second)
	if late := claimed.Sub(due); late < 0 || late > 250*time.Millisecond {
		t.Fatalf("claimed %s after the due time", late)
	}
	// The claim is a schedule write, so one more pass reads it; then quiet.
	time.Sleep(10 * schedulerGap)
	after, _ := log.read()
	time.Sleep(300 * time.Millisecond)
	if idle, _ := log.read(); idle != after {
		t.Fatalf("the scheduler ran %d passes with nothing due or changed", idle-after)
	}
	if after-before > 3 {
		t.Fatalf("the scheduler ran %d passes between the create and the claim", after-before)
	}
}

func TestSchedulerRearmsForAnEarlierScheduleAddedLater(t *testing.T) {
	store, principal, log := startScheduler(t)
	late := createSchedule(t, store, principal, time.Now().Add(time.Hour))
	time.Sleep(100 * time.Millisecond)
	due := time.Now().Add(300 * time.Millisecond)
	early := createSchedule(t, store, principal, due)
	claimed := waitClaim(t, log, early, 2*time.Second)
	if lag := claimed.Sub(due); lag < 0 || lag > 250*time.Millisecond {
		t.Fatalf("the earlier schedule was claimed %s after its due time", lag)
	}
	if _, claims := log.read(); !claims[late].IsZero() {
		t.Fatal("the later schedule was claimed early")
	}
}
