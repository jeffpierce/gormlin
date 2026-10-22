package ownership

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/jeffpierce/gormlin/internal/config"
	_ "github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	_ "github.com/jeffpierce/gormlin/internal/usage"
)

func TestIdleLeaseExpiryPreservesGrantAndSameOperationCanReacquire(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "idle-ownership.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	endpoint := seam.SurfaceEndpoint{EndpointID: "endpoint", Generation: 1, PrincipalID: "principal", HostID: "host"}
	a, err := New(ctx, NewStore(l), "target", 1, endpoint, func(context.Context, string) error { return nil }, nil, log)
	if err != nil {
		t.Fatal(err)
	}
	actor := seam.BrowserActor{OperationID: "op", ConversationID: "conversation", StandingAgentID: "agent", PrincipalID: "principal", HostID: "host", EndpointID: "endpoint", EndpointGeneration: 1, AttachmentID: "attachment", AttachmentRevision: 1, AcceptedAt: time.Now().UTC()}
	lifetime := make(chan struct{})
	if _, err = a.Acquire(ctx, actor, lifetime); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	expired := time.Now().UTC().Add(-time.Second)
	a.state.ExpiresAt = &expired
	a.mu.Unlock()
	deadline := time.Now().Add(3 * time.Second)
	for {
		state := a.Snapshot()
		if state.State == "human" && state.Cause == "lease_expired" {
			if !state.AutoAcquire || state.ChangedAt == nil || state.ReceiptID == "" {
				t.Fatalf("idle expiry lost grant or transition receipt: %+v", state)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("watcher did not release expired lease: %+v", state)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if enabled, _, err := NewStore(l).Settings(ctx); err != nil || !enabled {
		t.Fatalf("idle expiry revoked durable grant: enabled=%t err=%v", enabled, err)
	}
	if _, err = a.Acquire(ctx, actor, lifetime); err != nil {
		t.Fatalf("same accepted operation could not reacquire after idle release: %v", err)
	}
	owner := a.Snapshot()
	if err = a.Control("take_wheel", owner.Revision, actor.OperationID, endpoint); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Acquire(ctx, actor, lifetime); err == nil || !strings.Contains(err.Error(), "Watch it work") {
		t.Fatalf("explicit takeover did not explain exact-operation handback: %v", err)
	}
	state := a.Snapshot()
	if err = a.Control("allow_agent", state.Revision, "", endpoint); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Acquire(ctx, actor, lifetime); err == nil || !strings.Contains(err.Error(), "new human message") {
		t.Fatalf("new grant retroactively authorized an old accepted operation: %v", err)
	}
}

func TestStopAfterIdleExpiryStillResolvesLivePreviousOperation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "idle-stop.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	endpoint := seam.SurfaceEndpoint{EndpointID: "endpoint", Generation: 1, PrincipalID: "principal", HostID: "host"}
	a, err := New(ctx, NewStore(l), "target", 1, endpoint, func(context.Context, string) error { return nil }, nil, log)
	if err != nil {
		t.Fatal(err)
	}
	actor := seam.BrowserActor{OperationID: "live-op", ConversationID: "conversation", StandingAgentID: "agent", PrincipalID: "principal", HostID: "host", EndpointID: "endpoint", EndpointGeneration: 1, AttachmentID: "attachment", AttachmentRevision: 1, AcceptedAt: time.Now().UTC()}
	lifetime := make(chan struct{})
	if _, err = a.Acquire(ctx, actor, lifetime); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	expired := time.Now().UTC().Add(-time.Second)
	a.state.ExpiresAt = &expired
	a.mu.Unlock()
	deadline := time.Now().Add(3 * time.Second)
	for {
		s := a.Snapshot()
		if s.State == "human" && s.Cause == "lease_expired" {
			if !s.AutoAcquire || !s.Resumable || s.PreviousOwner == nil || s.PreviousOwner.OperationID != actor.OperationID {
				t.Fatalf("idle expiry lost grant or live exact-op handback: %+v", s)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("watcher did not release expired lease: %+v", s)
		}
		time.Sleep(10 * time.Millisecond)
	}
	var stopped seam.OpaqueID
	if err = a.Control("stop_agent", 0, "stale UI coordinate", endpoint, func(id seam.OpaqueID) {
		stopped = id
		close(lifetime)
	}); err != nil {
		t.Fatal(err)
	}
	final := a.Snapshot()
	if stopped != actor.OperationID || final.State != "human" || final.AutoAcquire || final.Resumable {
		t.Fatalf("Stop missed exact live operation or left handback advertised: stopped=%s state=%+v", stopped, final)
	}
}

func TestStartupRepairsOnlyReceiptProvenLegacyIdleRevocation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "legacy-idle.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	store := NewStore(l)
	oldActor := seam.BrowserActor{OperationID: "old-op", ConversationID: "old-conversation", StandingAgentID: "agent", PrincipalID: "principal", HostID: "host", EndpointID: "endpoint", EndpointGeneration: 1, AttachmentID: "attachment", AttachmentRevision: 1, AcceptedAt: time.Date(2026, 10, 16, 0, 0, 0, 0, time.UTC)}
	original := seam.BrowserOwnershipReceipt{
		ReceiptID: "legacy-idle", OperationID: "expiry-request", ParentOperationID: "old-op",
		TargetID: "old-target", Generation: 1, Cause: "lease_expired_requested",
		CreatedAt: time.Date(2026, 10, 16, 1, 5, 7, 0, time.UTC),
		Before:    seam.BrowserOwnership{Revision: 4, State: "agent", AutoAcquire: true, Owner: &oldActor, Cause: "acquired"},
		After:     seam.BrowserOwnership{Revision: 5, State: "transition", AutoAcquire: false, PreviousOwner: &oldActor, Resumable: true, Cause: "lease_expired_requested"},
	}
	if err = store.Record(ctx, original, false, time.Date(2026, 10, 15, 18, 0, 0, 0, time.UTC), true); err != nil {
		t.Fatal(err)
	}
	operator := seam.SurfaceEndpoint{EndpointID: "operator", Generation: 1, PrincipalID: "principal", HostID: "host"}
	enabled, eligibleAfter, recovered, reason, err := store.SettingsForStartup(ctx, "new-target", 2, operator)
	if err != nil || !enabled || !recovered || reason != "" || !eligibleAfter.After(original.CreatedAt) {
		t.Fatalf("receipt-proven idle grant was not safely recovered: enabled=%t recovered=%t eligible=%s reason=%s err=%v", enabled, recovered, eligibleAfter, reason, err)
	}
	var linked, cause string
	read, err := l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	if err = read.QueryRow(ctx, `SELECT cause,payload_json FROM browser_ownership_receipts ORDER BY rowid DESC LIMIT 1`).Scan(&cause, &linked); err != nil {
		t.Fatal(err)
	}
	var receipt seam.BrowserOwnershipReceipt
	if err = json.Unmarshal([]byte(linked), &receipt); err != nil || cause != "legacy_idle_grant_recovered" || receipt.RecoveryOfReceiptID != original.ReceiptID || receipt.After.State != "human" || !receipt.After.AutoAcquire {
		t.Fatalf("recovery receipt did not preserve causal link and human startup state: cause=%s receipt=%+v err=%v", cause, receipt, err)
	}
}

func TestStartupPreservesExplicitManualRevocation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "manual-latch.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	store := NewStore(l)
	manual := seam.BrowserOwnershipReceipt{ReceiptID: "manual", OperationID: "takeover", ParentOperationID: "old-op", TargetID: "old-target", Generation: 1, Cause: "take_wheel_requested", CreatedAt: time.Now().UTC(), Before: seam.BrowserOwnership{State: "agent", AutoAcquire: true}, After: seam.BrowserOwnership{State: "transition", AutoAcquire: false}}
	if err = store.Record(ctx, manual, false, time.Time{}, true); err != nil {
		t.Fatal(err)
	}
	operator := seam.SurfaceEndpoint{EndpointID: "operator", Generation: 1, PrincipalID: "principal", HostID: "host"}
	enabled, _, recovered, reason, err := store.SettingsForStartup(ctx, "new-target", 2, operator)
	if err != nil || enabled || recovered || reason != "take_wheel_requested" {
		t.Fatalf("explicit manual latch was not preserved: enabled=%t recovered=%t reason=%s err=%v", enabled, recovered, reason, err)
	}
}

func TestStartupDoesNotRecoverAcrossUnknownOrLaterManualReceipt(t *testing.T) {
	for _, cause := range []string{"future_writer_without_semantics", "manual_latch_preserved_future_semantics", "take_wheel"} {
		t.Run(cause, func(t *testing.T) {
			ctx := context.Background()
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "legacy-conflict.db"), log)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			if _, _, err = l.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			store := NewStore(l)
			oldActor := seam.BrowserActor{OperationID: "old-op", ConversationID: "old-conversation", StandingAgentID: "agent", PrincipalID: "principal", HostID: "host", EndpointID: "endpoint", EndpointGeneration: 1, AttachmentID: "attachment", AttachmentRevision: 1, AcceptedAt: time.Now().UTC()}
			original := seam.BrowserOwnershipReceipt{
				ReceiptID: "legacy-idle", OperationID: "expiry-request", ParentOperationID: "old-op",
				TargetID: "old-target", Generation: 1, Cause: "lease_expired_requested",
				CreatedAt: time.Date(2026, 10, 16, 1, 5, 7, 0, time.UTC),
				Before:    seam.BrowserOwnership{Revision: 4, State: "agent", AutoAcquire: true, Owner: &oldActor, Cause: "acquired"},
				After:     seam.BrowserOwnership{Revision: 5, State: "transition", AutoAcquire: false, PreviousOwner: &oldActor, Resumable: true, Cause: "lease_expired_requested"},
			}
			if err = store.Record(ctx, original, false, time.Time{}, true); err != nil {
				t.Fatal(err)
			}
			later := seam.BrowserOwnershipReceipt{
				ReceiptID: "later", OperationID: "later-op", TargetID: "old-target", Generation: 1,
				Cause: cause, CreatedAt: original.CreatedAt.Add(time.Second),
				Before: seam.BrowserOwnership{State: "human", AutoAcquire: false},
				After:  seam.BrowserOwnership{State: "human", AutoAcquire: false},
			}
			if err = store.Record(ctx, later, false, time.Time{}, true); err != nil {
				t.Fatal(err)
			}
			operator := seam.SurfaceEndpoint{EndpointID: "operator", Generation: 1, PrincipalID: "principal", HostID: "host"}
			enabled, _, recovered, reason, err := store.SettingsForStartup(ctx, "new-target", 2, operator)
			if err != nil || enabled || recovered || reason == "" {
				t.Fatalf("startup crossed a later %q receipt: enabled=%t recovered=%t reason=%s err=%v", cause, enabled, recovered, reason, err)
			}
		})
	}
}
