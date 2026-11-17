package codex

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAwaitNativeCompactionReturnsServerObservedTurnAndItem(t *testing.T) {
	events := make(chan managedprocess.Event, 2)
	events <- managedprocess.Event{Method: appserver.NotifItemCompleted, Params: json.RawMessage(`{"threadId":"thread-1","turnId":"compact-turn","item":{"id":"item-9","type":"contextCompaction"}}`)}
	events <- managedprocess.Event{Method: appserver.NotifTurnCompleted, Params: json.RawMessage(`{"threadId":"thread-1","turn":{"id":"compact-turn","status":"completed"}}`)}
	observation, err := awaitNativeCompaction(context.Background(), seam.ProviderSession{ProviderSessionID: "thread-1", ProviderTurnID: "prior-turn"}, events, make(chan struct{}), func() error { return nil }, nil)
	if err != nil || observation.Session.ProviderSessionID != "thread-1" || observation.Session.ProviderTurnID != "compact-turn" || observation.ItemID != "item-9" || observation.ObservedAt.IsZero() {
		t.Fatalf("unexpected observation: %+v err=%v", observation, err)
	}
}

func TestAwaitNativeCompactionRejectsFailedServerTurn(t *testing.T) {
	events := make(chan managedprocess.Event, 2)
	events <- managedprocess.Event{Method: appserver.NotifItemCompleted, Params: json.RawMessage(`{"threadId":"thread-1","turnId":"compact-turn","item":{"id":"item-9","type":"contextCompaction"}}`)}
	events <- managedprocess.Event{Method: appserver.NotifTurnCompleted, Params: json.RawMessage(`{"threadId":"thread-1","turn":{"id":"compact-turn","status":"failed"}}`)}
	observation, err := awaitNativeCompaction(context.Background(), seam.ProviderSession{ProviderSessionID: "thread-1", ProviderTurnID: "prior-turn"}, events, make(chan struct{}), func() error { return nil }, nil)
	if err == nil || !strings.Contains(err.Error(), "failed") || observation.ItemID == "" {
		t.Fatalf("failed outcome was hidden or completion evidence lost: %+v err=%v", observation, err)
	}
}

func TestAwaitNativeCompactionCorrelatesItemAndTerminalTurn(t *testing.T) {
	events := make(chan managedprocess.Event, 2)
	events <- managedprocess.Event{Method: appserver.NotifItemCompleted, Params: json.RawMessage(`{"threadId":"thread-1","turnId":"compact-turn","item":{"id":"item-9","type":"contextCompaction"}}`)}
	events <- managedprocess.Event{Method: appserver.NotifTurnCompleted, Params: json.RawMessage(`{"threadId":"thread-1","turn":{"id":"other-turn","status":"completed"}}`)}
	close(events)
	observation, err := awaitNativeCompaction(context.Background(), seam.ProviderSession{ProviderSessionID: "thread-1", ProviderTurnID: "prior-turn"}, events, make(chan struct{}), func() error { return nil }, nil)
	if err == nil || observation.ItemID == "" {
		t.Fatalf("unrelated terminal turn qualified compaction: %+v err=%v", observation, err)
	}
}

func TestAwaitNativeCompactionDrainsQueuedCompletionWhenOwnerCloses(t *testing.T) {
	events := make(chan managedprocess.Event, 2)
	events <- managedprocess.Event{Method: appserver.NotifItemCompleted, Params: json.RawMessage(`{"threadId":"thread-1","turnId":"compact-turn","item":{"id":"item-9","type":"contextCompaction"}}`)}
	events <- managedprocess.Event{Method: appserver.NotifTurnCompleted, Params: json.RawMessage(`{"threadId":"thread-1","turn":{"id":"compact-turn","status":"completed"}}`)}
	done := make(chan struct{})
	close(done)
	observation, err := awaitNativeCompaction(context.Background(), seam.ProviderSession{ProviderSessionID: "thread-1", ProviderTurnID: "prior-turn"}, events, done, func() error { return nil }, nil)
	if err != nil || observation.ItemID != "item-9" {
		t.Fatalf("queued matching completion was lost at owner close: %+v err=%v", observation, err)
	}
}
