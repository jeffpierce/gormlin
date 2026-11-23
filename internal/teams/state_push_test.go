package teams

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// probeSink records pushes and fails when one arrives while the store lock is held.
type probeSink struct {
	t      *testing.T
	store  *Store
	mu     sync.Mutex
	pushes []string
}

func (p *probeSink) Changed(topic seam.StateTopic, scope string, _ int64) {
	if !p.store.mu.TryLock() {
		p.t.Error("teams state pushed while the store lock is held")
		return
	}
	p.store.mu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pushes = append(p.pushes, string(topic)+"/"+scope)
}

func (p *probeSink) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.pushes)
}

func newProbeStore(t *testing.T) (*Store, *probeSink) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	l, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(l, log)
	sink := &probeSink{t: t, store: s}
	s.SetStateChangeSink(sink)
	return s, sink
}

func validTarget() *DeliveryTarget {
	return &DeliveryTarget{StandingAgentID: "agent-a", ConversationID: "conv-a", HeadID: "head-a", ExpectedConfigRevision: 1,
		ExpectedBinding: &seam.WorkBindingIntent{ModelBindingID: "b", AccountID: "a", RouteInstanceID: "r", RouteTypeID: "t", VendorModelID: "m",
			ExecutionMode: seam.ExecutionModeOrdinary, CredentialReferenceID: "c", CredentialSourceID: "s", BillingLaneID: "l"}}
}

// Every change a person sees in the Teams view reaches the other windows by one push of topic teams on the global
// scope, after the store lock is released: a message and its delivery lines (admit), a delivery settling (the wake
// cannot be queued here, so it settles failed), a read position moving, a channel created, a notice posted.
func TestTeamsChangesPushTeamsTopic(t *testing.T) {
	ctx := context.Background()
	s, sink := newProbeStore(t)
	want := func(step string, n int) {
		t.Helper()
		if got := sink.count(); got != n {
			t.Fatalf("%s: %d pushes, want %d (%v)", step, got, n, sink.pushes)
		}
	}
	// An agent whose coordinate is unavailable: the delivery line is written failed and nothing is woken.
	_, _, err := s.Admit(ctx, MessageRequest{CommandID: "c1", SenderID: "op", Channel: ChannelAgent, TargetAgentID: "agent-a", Body: "hi"},
		[]Recipient{{AgentID: "agent-a", Unavailable: "no conversation"}})
	if err != nil {
		t.Fatal(err)
	}
	want("admit with an unavailable recipient", 1)
	// A recipient that can be woken: the admit appends (push), the wake has no conversation authority so the delivery
	// settles failed (push).
	_, _, err = s.Admit(ctx, MessageRequest{CommandID: "c2", SenderID: "op", Channel: ChannelAgent, TargetAgentID: "agent-b", Body: "hi"},
		[]Recipient{{AgentID: "agent-b", Target: validTarget()}})
	if err != nil {
		t.Fatal(err)
	}
	want("admit then settle failed", 3)
	if _, err = s.MarkReadBound(ctx, "op", ChannelAgent, "agent-a", 1, 0); err != nil {
		t.Fatal(err)
	}
	want("read position moved", 4)
	if _, err = s.MarkReadBound(ctx, "op", ChannelAgent, "agent-a", 1, 0); err != nil {
		t.Fatal(err)
	}
	want("read position unchanged", 4)
	mutation, err := s.ManageChannel(ctx, "op", ChannelCommand{CommandID: "cmd-1", Action: "create", Name: "ops"})
	if err != nil {
		t.Fatal(err)
	}
	want("channel created", 5)
	if err = s.appendNotice("op", mutation.Channel, "a notice"); err != nil {
		t.Fatal(err)
	}
	want("notice posted", 6)
	reply := seam.TextContent("done")
	item := PendingDelivery{Message: Message{Channel: ChannelTeam, ChannelID: mutation.Channel.ChannelID, OwnerID: "op", ChannelRevision: mutation.Channel.Revision}, Delivery: Delivery{DeliveryID: "d1", TargetAgentID: "agent-a"}}
	if err = s.postReply(item, &reply); err != nil {
		t.Fatal(err)
	}
	want("a member's reply posted", 7)
	for _, push := range sink.pushes {
		if push != "teams/"+seam.StateScopeGlobal {
			t.Fatalf("push %q, want topic teams on the global scope", push)
		}
	}
}
