package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type mainMessageAgents map[seam.OpaqueID]*seam.StandingAgentDefinition

func (a mainMessageAgents) ReadStandingAgent(_ context.Context, id seam.OpaqueID) (*seam.StandingAgentDefinition, error) {
	return a[id], nil
}

func (a mainMessageAgents) ListStandingAgents(context.Context) ([]seam.StandingAgentDefinition, []seam.StandingAgentRefusal, error) {
	return nil, nil, nil
}

func TestAgentMainMessageBatchesAtTurnEnd(t *testing.T) {
	s, main, replacement := rehomeFixture(t)
	ctx := context.Background()
	authority := config.NewAuthority(config.Defaults(), nil)
	authority.SetStandingAgentEntries(mainMessageAgents{
		main.StandingAgentID: {StandingAgentID: main.StandingAgentID, DisplayName: "Target", Enabled: true, Standing: true},
	})
	oldAuthority := hub.standingAuthority()
	t.Cleanup(func() { hub.setAuthority(oldAuthority) })
	s.SetStandingAgentAuthority(authority)
	if _, _, err := hub.setRoute(ctx, string(main.StandingAgentID), main.ConversationID); err != nil {
		t.Fatal(err)
	}
	send := func() seam.InboxItem {
		t.Helper()
		item, err := s.SendMainMessage(ctx, ctx, "test", seam.StandingAgentID, main.StandingAgentID, "handoff", "normal")
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	first, second, third := send(), send(), send()
	boundary, err := s.PrepareInboxTurn(ctx, seam.LiveControlTarget{Conversation: main}, 0)
	if err != nil || len(boundary.Items) != 0 {
		t.Fatalf("agent messages crossed tool boundary: %+v, %v", boundary, err)
	}
	operator, err := s.SubmitInbox(ctx, localGateCommand(main.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	items, err := s.PrepareInboxStart(ctx, main.ConversationID)
	ids := []seam.OpaqueID{operator.ItemID, first.ItemID, second.ItemID, third.ItemID}
	if err != nil || validatePendingInboxSnapshot(items, ids, nil) != nil {
		t.Fatalf("expected one operator-first batch: %+v, %v", items, err)
	}
	input := seam.InboxContent(items)
	if !strings.Contains(input.Blocks[1].Text, "Message from Prime ("+string(seam.StandingAgentID)+"), another standing agent. Urgency: normal. Sent: ") {
		t.Fatalf("missing host attribution: %+v", input.Blocks[1])
	}
	var saved inboxQueueLine
	facts, err := s.transcriptFiles.FactHistory(ctx, string(main.ConversationID), factInboxQueue)
	if err != nil || len(facts) != 4 {
		t.Fatalf("queue facts: %d, %v", len(facts), err)
	}
	if err := json.Unmarshal(facts[0], &saved); err != nil || saved.Send == nil || saved.Item == nil || saved.Item.AgentMessage == nil ||
		saved.Item.ItemID != first.ItemID || !saved.Item.CreatedAt.Equal(first.CreatedAt) || saved.Item.AgentMessage.TargetID != main.StandingAgentID ||
		saved.Item.Content.Blocks[0].Text != "handoff" {
		t.Fatalf("replay metadata missing from queue fact: %+v, %v", saved, err)
	}
	if err := s.claimInboxStart(ctx, seam.SendCommand{ConversationID: main.ConversationID, InboxItems: ids, InboxBatch: items, Input: input}, "follow-up"); err != nil {
		t.Fatal(err)
	}
	if more, err := s.PrepareInboxStart(ctx, main.ConversationID); err != nil || len(more) != 0 {
		t.Fatalf("batch left work for a second turn: %+v, %v", more, err)
	}
	stale := send()
	if _, _, err := hub.setRoute(ctx, string(main.StandingAgentID), replacement.ConversationID); err != nil {
		t.Fatal(err)
	}
	if pending, err := s.PrepareInboxStart(ctx, main.ConversationID); err != nil || len(pending) != 0 {
		t.Fatalf("old Main got a batch: %+v, %v", pending, err)
	}
	refused, ok := s.ReadInboxItem(stale.ItemID)
	if !ok || refused.State != seam.InboxStateFailed || refused.Cause != agentMainChanged {
		t.Fatalf("changed Main refusal missing: %+v", refused)
	}
}

func TestAgentMainMessageTargetRefusals(t *testing.T) {
	s, _, _ := rehomeFixture(t)
	ctx := context.Background()
	authority := config.NewAuthority(config.Defaults(), nil)
	authority.SetStandingAgentEntries(mainMessageAgents{
		"disabled": {StandingAgentID: "disabled", Standing: true},
		"no-main":  {StandingAgentID: "no-main", Standing: true, Enabled: true},
	})
	oldAuthority := hub.standingAuthority()
	t.Cleanup(func() { hub.setAuthority(oldAuthority) })
	s.SetStandingAgentAuthority(authority)
	for target, cause := range map[seam.OpaqueID]string{
		"unknown": "identity_unavailable", "disabled": "agent_disabled", "no-main": "agent_route_missing",
	} {
		_, err := s.SendMainMessage(ctx, ctx, "test", seam.StandingAgentID, target, "handoff", "normal")
		var failure seam.TypedError
		if !errors.As(err, &failure) || failure.UnderlyingCause.Type != cause {
			t.Errorf("%s: expected %s, got %v", target, cause, err)
		}
	}
}
