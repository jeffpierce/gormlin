package teams

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type sendDirectoryFunc func(context.Context) (DirectorySnapshot, error)

func (f sendDirectoryFunc) Snapshot(ctx context.Context) (DirectorySnapshot, error) {
	return f(ctx)
}

func sendFixtureRoute() seam.RouteModelCoordinate {
	return seam.RouteModelCoordinate{
		RouteModelIntent: seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type",
			BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary,
			CredentialReference: "credential", CredentialGeneration: 1, RouteGeneration: 1, ConfigurationRevision: 2},
		ObservationProvenance: seam.RouteModelObservationUnavailable,
	}
}

func sendFixtureMember(id string) Member {
	return Member{StandingAgentID: id, Enabled: true,
		Target: &DeliveryTarget{StandingAgentID: id, ConversationID: "conversation-" + id, HeadID: "head"}}
}

func TestSendRefreshesDirectoryAndRetainsQualifiedPayer(t *testing.T) {
	ctx := context.Background()
	store, _ := newProbeStore(t)
	choice := sendFixtureRoute()
	reads := 0
	a := NewAuthority(store, sendDirectoryFunc(func(context.Context) (DirectorySnapshot, error) {
		reads++
		members := []Member{sendFixtureMember("current")}
		if reads == 1 {
			members = append(members, sendFixtureMember("removed"))
		}
		return DirectorySnapshot{Revision: uint64(reads), ConfigRevision: uint64(reads), Members: members}, nil
	}), store.log)
	payer := string(choice.BillingLaneID)
	a.SetRouteModelChoiceReader(func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
		return choice, seam.UsageBindingMetadata{BillingLaneID: payer}, nil
	})
	req := MessageRequest{CommandID: "broadcast", SenderID: "op", Channel: ChannelBroadcast, Body: "hello", RouteModel: &choice.RouteModelIntent}
	reply, err := a.Send(ctx, req)
	if err != nil || len(reply.Deliveries) != 1 || reply.Deliveries[0].TargetAgentID != "current" {
		t.Fatalf("send must use refreshed recipients: %+v, %v", reply, err)
	}
	del := reply.Deliveries[0]
	if del.Target == nil || del.Target.RouteModel == nil || del.Target.RouteModel.BillingLaneID != choice.BillingLaneID ||
		del.Target.ExpectedConfigRevision != choice.ConfigurationRevision || del.State != DeliveryFailed {
		t.Fatalf("delivery must retain exact payer and settle the unavailable inbox: %+v", del)
	}
	payer = "wrong-payer"
	req.CommandID = "bad-payer"
	if _, err = a.Send(ctx, req); !errors.Is(err, ErrTargetUnavailable) {
		t.Fatalf("mismatched payer was not refused: %v", err)
	}
}

func TestNamedSendUsesCurrentMembersAndReplaysAfterReload(t *testing.T) {
	ctx := context.Background()
	store, _ := newProbeStore(t)
	mutate := func(command ChannelCommand) NamedChannel {
		t.Helper()
		result, err := store.ManageChannel(ctx, "op", command)
		if err != nil {
			t.Fatal(err)
		}
		return result.Channel
	}
	ch := mutate(ChannelCommand{CommandID: "create", Action: "create", Name: "ops"})
	mutate(ChannelCommand{CommandID: "assign-a", Action: "assign", ChannelID: ch.ChannelID, StandingAgentID: "a"})
	mutate(ChannelCommand{CommandID: "assign-b", Action: "assign", ChannelID: ch.ChannelID, StandingAgentID: "b"})
	choice := sendFixtureRoute()
	a := NewAuthority(store, sendDirectoryFunc(func(context.Context) (DirectorySnapshot, error) {
		return DirectorySnapshot{Revision: 2, ConfigRevision: 2, Members: []Member{sendFixtureMember("a"), sendFixtureMember("b")}}, nil
	}), store.log)
	a.SetRouteModelChoiceReader(func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
		ch = mutate(ChannelCommand{CommandID: "remove-a", Action: "remove", ChannelID: ch.ChannelID, StandingAgentID: "a"})
		return choice, seam.UsageBindingMetadata{BillingLaneID: string(choice.BillingLaneID)}, nil
	})
	req := MessageRequest{CommandID: "send", SenderID: "op", Channel: ChannelTeam, ChannelID: ch.ChannelID, Body: "hello", RouteModel: &choice.RouteModelIntent}
	reply, err := a.Send(ctx, req)
	if err != nil || reply.Message.ChannelRevision != ch.Revision || len(reply.Deliveries) != 1 || reply.Deliveries[0].TargetAgentID != "b" {
		t.Fatalf("send must use live membership and revision: %+v, %v", reply, err)
	}
	mutate(ChannelCommand{CommandID: "archive", Action: "archive", ChannelID: ch.ChannelID})
	reloaded := NewAuthority(NewStore(store.homes, store.log), sendDirectoryFunc(func(context.Context) (DirectorySnapshot, error) {
		t.Fatal("replay read the live directory")
		return DirectorySnapshot{}, nil
	}), store.log)
	replay, err := reloaded.Send(ctx, req)
	if err != nil || replay.Message.MessageID != reply.Message.MessageID || len(replay.Deliveries) != 1 ||
		replay.Deliveries[0].DeliveryID != reply.Deliveries[0].DeliveryID {
		t.Fatalf("replay must return existing message and delivery IDs: %+v, %v", replay, err)
	}
	wrongRoute := *req.RouteModel
	wrongRoute.BillingLaneID = "other"
	req.RouteModel = &wrongRoute
	if _, err := reloaded.Send(ctx, req); !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("changed selection reused the command: %v", err)
	}
	req.RouteModel = &choice.RouteModelIntent
	req.CommandID = "fresh-send"
	if _, err := a.Send(ctx, req); !errors.Is(err, ErrChannelArchived) {
		t.Fatalf("archived channel admitted a fresh send: %v", err)
	}
	mutate(ChannelCommand{CommandID: "unarchive", Action: "unarchive", ChannelID: ch.ChannelID})
	mutate(ChannelCommand{CommandID: "remove-b", Action: "remove", ChannelID: ch.ChannelID, StandingAgentID: "b"})
	if _, err := a.Send(ctx, req); !errors.Is(err, ErrNoRecipients) {
		t.Fatalf("empty channel admitted a fresh send: %v", err)
	}
}
