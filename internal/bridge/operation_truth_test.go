package bridge

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type lifecycleTruthHost struct{ mutations atomic.Int32 }

func (h *lifecycleTruthHost) RetireStandingAgent(context.Context, seam.OpaqueID) (seam.StandingAgentRetirement, error) {
	h.mutations.Add(1)
	return seam.StandingAgentRetirement{}, nil
}
func (h *lifecycleTruthHost) RestoreStandingAgent(context.Context, seam.OpaqueID) (seam.StandingAgentRetirement, error) {
	h.mutations.Add(1)
	return seam.StandingAgentRetirement{}, nil
}
func (*lifecycleTruthHost) ListRetiredStandingAgents(context.Context) ([]seam.RetiredStandingAgent, error) {
	return nil, nil
}

func TestLifecycleTruthRejectsReplyMutationAndKeepsCommandLane(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	lanes := NewLanes(log)
	defer lanes.Close(context.Background())
	ch := &fakePageChannel{}
	host := &lifecycleTruthHost{}
	Attach(ch, Deps{Log: log, Lanes: lanes, AgentLifecycle: host})
	for _, schema := range []string{SchemaAgentRetire, SchemaAgentRestore, SchemaAgentRetired} {
		raw, _ := json.Marshal(Envelope{SchemaVersion: schema, CorrelationID: schema, Payload: json.RawMessage(`{"standing_agent_id":"agent"}`)})
		ch.invoke("reply", raw)
	}
	if len(ch.snapshot()) != 3 || host.mutations.Load() != 0 {
		t.Fatal("reply envelope reached lifecycle authority")
	}
	entered, release := make(chan struct{}), make(chan struct{})
	// A command is ordered with the other commands of its route: block that route, and the retire queues behind it.
	lanes.MarkReceived("block-command", SchemaAgentRetire, false)
	lanes.Submit(seam.LaneCommand, "block-command", func(context.Context) { close(entered); <-release })
	<-entered
	raw, _ := json.Marshal(Envelope{SchemaVersion: SchemaAgentRetire, CorrelationID: "retire-command", Payload: json.RawMessage(`{"standing_agent_id":"agent"}`)})
	ch.invoke("command", raw)
	if lanes.Depths()[seam.LaneCommand].Depth != 1 || host.mutations.Load() != 0 {
		close(release)
		t.Fatal("retire did not queue on command lane")
	}
	close(release)
	waitForPosts(t, ch, 4)
	if host.mutations.Load() != 1 {
		t.Fatal("valid command did not reach authority once")
	}
	t.Log("reply retire/restore/list rejected before authority; valid retire serialized behind the earlier command of its route")
}

type ms365TruthHost struct{ entered chan string }

func (h *ms365TruthHost) Status(ctx context.Context) (seam.MS365Status, error) {
	h.entered <- "status"
	<-ctx.Done()
	return seam.MS365Status{}, ctx.Err()
}
func (h *ms365TruthHost) Do(ctx context.Context, _ seam.MS365ActionRequest) (seam.MS365Status, error) {
	h.entered <- "configure"
	<-ctx.Done()
	return seam.MS365Status{}, ctx.Err()
}

func TestMS365TruthHeldWorkDoesNotBlockDiagnosticsAndSettlesOnClose(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	lanes := NewLanes(log)
	defer lanes.Close(context.Background())
	ch := &fakePageChannel{}
	host := &ms365TruthHost{entered: make(chan string, 2)}
	Attach(ch, Deps{Log: log, Lanes: lanes, MS365: host})
	for _, request := range []struct{ kind, schema, payload string }{{"command", SchemaMS365Action, `{"action":"configure"}`}, {"query", SchemaMS365Status, `{}`}} {
		raw, _ := json.Marshal(Envelope{SchemaVersion: request.schema, CorrelationID: request.schema, Payload: json.RawMessage(request.payload)})
		ch.invoke(request.kind, raw)
	}
	for i := 0; i < 2; i++ {
		select {
		case <-host.entered:
		case <-time.After(time.Second):
			t.Fatal("MS365 work did not start independently")
		}
	}
	diagnostic := make(chan struct{})
	lanes.Submit(seam.LaneDiagnostic, "unrelated-diagnostic", func(context.Context) { close(diagnostic) })
	select {
	case <-diagnostic:
	case <-time.After(time.Second):
		t.Fatal("MS365 work blocked diagnostic FIFO")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := lanes.Close(ctx); err != nil {
		t.Fatal(err)
	}
	waitForPosts(t, ch, 2)
	t.Log("synthetic configure and status held; unrelated diagnostic completed; shutdown cancelled and settled both correlated replies")
}
