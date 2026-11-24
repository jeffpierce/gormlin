package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestInboxControlCollisionAndLostAcknowledgement(t *testing.T) {
	ctx := context.Background()
	s, target, items := workingTurnInboxFixture(t)
	endpoint := seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"}
	req := seam.LiveControlBegin{CommandID: items[0].ItemID, Action: seam.LiveControlSteer, Target: target,
		Actor: seam.LiveControlActor{PrincipalID: "principal", Endpoint: &endpoint}, Text: "correction", Mode: "forceful"}
	before, _ := s.ReadInboxItem(req.CommandID)
	if _, err := s.SubmitInboxControl(ctx, req); err == nil {
		t.Fatal("overwrote retained item")
	}
	after, _ := s.ReadInboxItem(req.CommandID)
	if after.Revision != before.Revision || after.Send.MessageID != before.Send.MessageID {
		t.Fatal("collision changed retained item")
	}
	req.CommandID = seam.NewOpaqueID()
	first, err := s.SubmitInboxControl(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	changed := req
	changed.Text = "different"
	if _, err = s.SubmitInboxControl(ctx, changed); err == nil {
		t.Fatal("accepted changed replay")
	}
	files := s.transcriptFiles
	unlockConv1 := files.lockConv(string(first.Item.ConversationID), "test")
	state, _, _, err := files.state(string(first.Item.ConversationID))
	if err != nil {
		unlockConv1()
		t.Fatal(err)
	}
	var entry string
	for _, line := range state.ordered {
		if line.Kind != factKinds || line.Fact != factInboxQueue {
			continue
		}
		var q inboxQueueLine
		if json.Unmarshal(line.Value, &q) == nil && q.ItemID == req.CommandID {
			entry = line.EntryID
		}
	}
	unlockConv1()
	if entry == "" {
		t.Fatal("missing queue fact")
	}
	f := s.flight()
	f.mu.Lock()
	delete(f.inbox, req.CommandID)
	delete(f.live, req.CommandID)
	f.inboxSubmissions[req.CommandID] = &inboxSubmissionAttempt{item: first.Item, principal: "principal", mode: req.Mode,
		control: &inboxControlAttempt{request: req, command: first.Command, interrupt: first.Interrupt},
		cause:   &TranscriptAppendError{ConversationID: string(first.Item.ConversationID), EntryID: entry, MayHaveWritten: true, Err: errors.New("synthetic lost acknowledgement")}}
	f.mu.Unlock()
	replayed, err := s.SubmitInboxControl(ctx, req)
	if err != nil || replayed.Item.Send.MessageID != first.Item.Send.MessageID || replayed.Command.ReceiptID != first.Command.ReceiptID {
		t.Fatalf("exact reconciliation: %+v %v", replayed, err)
	}
	assertInboxQueueFactCount(t, s, first.Item.ConversationID, req.CommandID, 1)
}

func TestDiscordColdPartialIdentityAndCollision(t *testing.T) {
	ctx := context.Background()
	s, target, _ := rehomeFixture(t)
	resetDiscordBooks()
	t.Cleanup(resetDiscordBooks)
	if err := RegisterDiscordRoute("integration", "bot", "channel", "prior", target.ConversationID, "attachment"); err != nil {
		t.Fatal(err)
	}
	a := seam.DiscordInboxAdmission{Endpoint: seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"},
		Source: seam.DiscordSourceEvent{IntegrationID: "integration", EventID: "event", BotID: "bot", OperatorID: "operator", DMChannelID: "channel", BindingRev: 1, ConfigRev: 1, RouteIntent: &seam.DiscordRouteIntent{RemoteMessageID: "prior"}}, Content: seam.TextContent("hello")}
	occupied, fresh := seam.NewOpaqueID(), seam.NewOpaqueID()
	f := s.flight()
	f.mu.Lock()
	f.inbox[occupied] = &inboxRecord{item: seam.InboxItem{ItemID: occupied, ConversationID: target.ConversationID, State: "pending"}, rehome: &inboxRehomeAttempt{}}
	f.mu.Unlock()
	ids := []seam.OpaqueID{occupied, fresh}
	gen := func() seam.OpaqueID { id := ids[0]; ids = ids[1:]; return id }
	first, err := s.submitDiscordInbox(ctx, a, gen)
	if err != nil || first.Item.ItemID != fresh {
		t.Fatalf("collision admission: %+v %v", first, err)
	}
	if item, ok := s.ReadInboxItem(occupied); !ok || item.ItemID != occupied {
		t.Fatal("lost reserved item")
	}
	changed := a
	changed.Content = seam.TextContent("changed")
	if _, err = s.SubmitDiscordInbox(ctx, changed); err == nil {
		t.Fatal("accepted changed redelivery")
	}

	// A new cold fixture has a durable event but no queue. It must reuse the
	// recorded full item and reject a legacy event lacking exact request proof.
	a.Source.EventID = "cold-event"
	id := seam.NewOpaqueID()
	item := first.Item
	item.ItemID = id
	send := *item.Send
	send.CommandID, send.MessageID = id, seam.NewOpaqueID()
	item.Send = &send
	identity, err := discordAdmissionIdentity(a)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := discordAttemptDigest(identity, item)
	if err != nil {
		t.Fatal(err)
	}
	dest := seam.DiscordDestination{IntegrationID: "integration", BotID: "bot", OperatorID: "operator", DMChannelID: "channel", BindingRev: 1, ConfigRev: 1}
	line := discordEventLine{IntegrationID: "integration", EventID: "cold-event", BotID: "bot", OperatorID: "operator", DMChannelID: "channel", ItemID: id, Destination: &dest, PendingItem: &item, RequestDigest: digest, PendingSend: item.Send, PendingOrigin: item.Send.Origin, PendingEndpoint: &item.Send.Origin.Endpoint}
	if err = s.transcriptFiles.AppendFact(ctx, string(target.ConversationID), factDiscordEventAdmitted, line); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(line)
	if _, err = applyDiscordFact(target.ConversationID, factDiscordEventAdmitted, time.Now(), raw); err != nil {
		t.Fatal(err)
	}
	cold, err := s.SubmitDiscordInbox(ctx, a)
	if err != nil || cold.Item.ItemID != id || cold.Item.Send.MessageID != send.MessageID {
		t.Fatalf("cold retry: %+v %v", cold, err)
	}
	a.Source.EventID = "legacy-event"
	line.EventID, line.ItemID, line.PendingItem, line.RequestDigest = "legacy-event", seam.NewOpaqueID(), nil, ""
	raw, _ = json.Marshal(line)
	if _, err = applyDiscordFact(target.ConversationID, factDiscordEventAdmitted, time.Now(), raw); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SubmitDiscordInbox(ctx, a); err == nil {
		t.Fatal("legacy identity authorized a new effect")
	}
}

func TestDiscordAdmissionLostAcknowledgementsAndBusyRetry(t *testing.T) {
	ctx := context.Background()
	s, target, _ := rehomeFixture(t)
	resetDiscordBooks()
	t.Cleanup(resetDiscordBooks)
	if err := RegisterDiscordRoute("integration", "bot", "channel", "prior", target.ConversationID, "attachment"); err != nil {
		t.Fatal(err)
	}
	a := seam.DiscordInboxAdmission{Endpoint: seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"},
		Source: seam.DiscordSourceEvent{IntegrationID: "integration", EventID: "lost-ack", BotID: "bot", OperatorID: "operator", DMChannelID: "channel", BindingRev: 1, ConfigRev: 1, RouteIntent: &seam.DiscordRouteIntent{RemoteMessageID: "prior"}}, Content: seam.TextContent("retained")}
	first, err := s.SubmitDiscordInbox(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	files := s.transcriptFiles
	unlockConv2 := files.lockConv(string(target.ConversationID), "test")
	state, _, _, err := files.state(string(target.ConversationID))
	if err != nil {
		unlockConv2()
		t.Fatal(err)
	}
	var event discordEventLine
	var eventEntry, queueEntry string
	for _, line := range state.ordered {
		if line.Kind != factKinds {
			continue
		}
		if line.Fact == factDiscordEventAdmitted {
			var e discordEventLine
			if json.Unmarshal(line.Value, &e) == nil && e.EventID == a.Source.EventID {
				event, eventEntry = e, line.EntryID
			}
		}
		if line.Fact == factInboxQueue {
			var q inboxQueueLine
			if json.Unmarshal(line.Value, &q) == nil && q.ItemID == first.Item.ItemID {
				queueEntry = line.EntryID
			}
		}
	}
	count := len(state.ordered)
	unlockConv2()
	if eventEntry == "" || queueEntry == "" {
		t.Fatal("missing initial exact facts")
	}
	identity, err := discordAdmissionIdentity(a)
	if err != nil {
		t.Fatal(err)
	}
	pending := &inboxSubmissionAttempt{item: seam.InboxItem{ItemID: first.Item.ItemID, ConversationID: target.ConversationID}}
	attempt := &discordInboxAttempt{identity: identity, target: first.Conversation, attachment: first.Attachment, item: first.Item, event: event, reservation: pending,
		eventCause: &TranscriptAppendError{ConversationID: string(target.ConversationID), EntryID: eventEntry, MayHaveWritten: true, Err: errors.New("event acknowledgement lost")},
		queueCause: &TranscriptAppendError{ConversationID: string(target.ConversationID), EntryID: queueEntry, MayHaveWritten: true, Err: errors.New("queue acknowledgement lost")}}
	f := s.flight()
	f.mu.Lock()
	delete(f.inbox, first.Item.ItemID)
	f.inboxSubmissions[first.Item.ItemID] = pending
	f.mu.Unlock()
	key := [2]string{"integration", "lost-ack"}
	discordState.mu.Lock()
	source := discordState.sources[key]
	source.attempt = attempt
	discordState.sources[key] = source
	discordState.mu.Unlock()
	attempt.mu.Lock()
	concurrent := make(chan error, 1)
	go func() { _, e := s.SubmitDiscordInbox(ctx, a); concurrent <- e }()
	select {
	case e := <-concurrent:
		if e == nil {
			attempt.mu.Unlock()
			t.Fatal("concurrent retry ignored active attempt")
		}
	case <-time.After(5 * time.Second):
		attempt.mu.Unlock()
		t.Fatal("concurrent retry blocked on active attempt")
	}
	attempt.mu.Unlock()
	changed := a
	changed.Content = seam.TextContent("changed")
	if _, err = s.SubmitDiscordInbox(ctx, changed); err == nil {
		t.Fatal("changed uncertain retry accepted")
	}
	retry, err := s.SubmitDiscordInbox(ctx, a)
	if err != nil || retry.Item.ItemID != first.Item.ItemID || retry.Item.Send.MessageID != first.Item.Send.MessageID {
		t.Fatalf("exact retry: %+v %v", retry, err)
	}
	unlockConv3 := files.lockConv(string(target.ConversationID), "test")
	state, _, _, err = files.state(string(target.ConversationID))
	if err != nil {
		unlockConv3()
		t.Fatal(err)
	}
	after := len(state.ordered)
	unlockConv3()
	if after != count {
		t.Fatalf("reconciliation appended new facts: before %d after %d", count, after)
	}
}
