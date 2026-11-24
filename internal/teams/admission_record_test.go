package teams

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func broadcastFixture(store *Store, directory sendDirectoryFunc) (*Authority, seam.TeamsSendCommand, seam.SurfaceEndpoint) {
	choice := sendFixtureRoute()
	if directory == nil {
		directory = func(context.Context) (DirectorySnapshot, error) {
			return DirectorySnapshot{Revision: 2, ConfigRevision: 2, Members: []Member{
				{StandingAgentID: "a", Enabled: true}, {StandingAgentID: "b", Enabled: true},
			}}, nil
		}
	}
	authority := NewAuthority(store, directory, store.log)
	authority.SetRouteModelChoiceReader(func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
		return choice, seam.UsageBindingMetadata{BillingLaneID: string(choice.BillingLaneID)}, nil
	})
	return authority, seam.TeamsSendCommand{CommandID: "retry", Channel: seam.TeamsChannelBroadcast, Body: "hello", RouteModel: &choice.RouteModelIntent},
		seam.SurfaceEndpoint{PrincipalID: "operator"}
}

func TestSendPersistenceFailureLeavesNoAdmissionForRetryOrBootRead(t *testing.T) {
	ctx := context.Background()
	store, _ := newProbeStore(t)
	store.SetConversationStore(conversation.NewStore(store.homes, store.log))
	a, cmd, endpoint := broadcastFixture(store, nil)
	host := NewHost(a, nil)
	rel := fileFor(destKey{kind: ChannelBroadcast})
	path, err := store.homes.Files.Path(rel)
	if err != nil {
		t.Fatal(err)
	}
	// An occupied destination makes the real append fail before writing.
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := host.Send(ctx, endpoint, cmd); err == nil || !strings.Contains(err.Error(), "persist admission") {
		t.Fatalf("expected a persistence error, got %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	cold := NewStore(store.homes, store.log)
	cold.SetConversationStore(conversation.NewStore(cold.homes, cold.log))
	coldAuthority, _, _ := broadcastFixture(cold, nil)
	bootView, err := NewHost(coldAuthority, nil).Read(ctx, endpoint, seam.TeamsReadQuery{Channel: cmd.Channel, Limit: 100})
	if err != nil || len(bootView.Messages) != 0 || bootView.Diagnostics.MessagesAdmitted != 0 {
		t.Fatalf("failed append appeared in boot projection: %+v, %v", bootView, err)
	}

	reply, err := host.Send(ctx, endpoint, cmd)
	if err != nil || len(reply.Projection.Messages) != 1 {
		t.Fatalf("exact retry did not admit one message: %+v, %v", reply, err)
	}
	message := reply.Projection.Messages[0]
	if got := len(reply.Projection.Deliveries[message.MessageID]); got != 2 {
		t.Fatalf("exact retry exposed %d deliveries, want both", got)
	}
}

func TestUncertainAdmissionFencesLiveReplayAndColdReadChecksFullDeliverySet(t *testing.T) {
	for _, completeRows := range []int{0, 1, 2, 3} {
		t.Run(fmt.Sprintf("completeRows=%d", completeRows), func(t *testing.T) {
			ctx := context.Background()
			store, _ := newProbeStore(t)
			a, cmd, endpoint := broadcastFixture(store, nil)
			host := NewHost(a, nil)
			req := MessageRequest{CommandID: string(cmd.CommandID), SenderID: string(endpoint.PrincipalID), Channel: ChannelBroadcast, Body: cmd.Body, RouteModel: cmd.RouteModel}
			now := time.Now().UTC()
			rows := []transcriptLine{
				{Kind: lineMessage, MessageID: "original", CommandID: req.CommandID, SenderID: req.SenderID,
					Channel: req.Channel, Body: req.Body, At: now, RouteSelection: retainedSelection(req.RouteModel), InitialDeliveryCount: 2},
				{Kind: lineDelivery, MessageID: "original", At: now, DeliveryID: "a-id", TargetAgentID: "a", ConversationID: "conv-a", State: string(DeliveryPending)},
				{Kind: lineDelivery, MessageID: "original", At: now, DeliveryID: "b-id", TargetAgentID: "b", ConversationID: "conv-b", State: string(DeliveryPending)},
			}
			failure := errors.New("injected append failure")
			store.mu.Lock()
			if err := store.loadLocked(); err != nil {
				store.mu.Unlock()
				t.Fatal(err)
			}
			d := store.destLocked(admissionKey(req))
			err := store.commitAdmissionLocked(d, rows, func(rel string, rows []transcriptLine) (bool, error) {
				for _, row := range rows[:completeRows] {
					if err := store.homes.Files.AppendJSONL(rel, row); err != nil {
						return false, err
					}
				}
				if completeRows < len(rows) {
					path, err := store.homes.Files.Path(rel)
					if err != nil {
						return false, err
					}
					if err := os.MkdirAll(store.homes.Files.Root()+"/"+transcriptDir, 0700); err != nil {
						return false, err
					}
					tail, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
					if err != nil {
						return false, err
					}
					_, err = tail.WriteString(`{"kind":"teams.`)
					if closeErr := tail.Close(); err == nil {
						err = closeErr
					}
					if err != nil {
						return false, err
					}
				}
				return true, failure
			})
			store.mu.Unlock()
			if !errors.Is(err, errAdmissionWriteUncertain) || !errors.Is(err, failure) {
				t.Fatalf("expected unresolved write, got %v", err)
			}
			if _, err := host.Send(ctx, endpoint, cmd); !errors.Is(err, errAdmissionWriteUncertain) {
				t.Fatalf("exact retry ignored the uncertain write: %v", err)
			}
			second := cmd
			second.CommandID = "other-command"
			if _, err := host.Send(ctx, endpoint, second); !errors.Is(err, errAdmissionWriteUncertain) {
				t.Fatalf("second send appended behind the unresolved write: %v", err)
			}
			// A cold store reads the real transcript. A complete admission is
			// visible, but its pending wakes may never be submitted again.
			cold := NewStore(store.homes, store.log)
			cold.SetConversationStore(conversation.NewStore(cold.homes, cold.log))
			coldAuthority, _, _ := broadcastFixture(cold, nil)
			coldHost := NewHost(coldAuthority, nil)
			view, err := coldHost.Read(ctx, endpoint, seam.TeamsReadQuery{Channel: cmd.Channel, Limit: 100})
			if err != nil {
				t.Fatal(err)
			}
			if completeRows == 0 {
				if len(view.Messages) != 0 || len(view.Deliveries) != 0 {
					t.Fatalf("torn admission visible after boot: %+v", view)
				}
				reply, err := coldHost.Send(ctx, endpoint, cmd)
				if err != nil || len(reply.Projection.Messages) != 1 || reply.Projection.Messages[0].MessageID == rows[0].MessageID {
					t.Fatalf("retry after torn write did not admit a fresh record: %+v, %v", reply, err)
				}
				return
			}
			if completeRows < len(rows) {
				if len(view.Messages) != 1 || len(view.Deliveries[rows[0].MessageID]) != completeRows-1 {
					t.Fatalf("retained prefix was lost: %+v", view)
				}
				if _, err := coldAuthority.RecoverPending(ctx, 100); err != nil {
					t.Fatal(err)
				}
				coldAuthority.directory = sendDirectoryFunc(func(context.Context) (DirectorySnapshot, error) {
					t.Fatal("replay of an incomplete admission prepared a second send")
					return DirectorySnapshot{}, nil
				})
				if _, err := coldHost.Send(ctx, endpoint, cmd); !errors.Is(err, errAdmissionUnproven) {
					t.Fatalf("exact retry must refuse uncertain fan-out: %v", err)
				}
				return
			}
			wantBootAdmission(t, view)
			reply, err := coldHost.Send(ctx, endpoint, cmd)
			if err != nil {
				t.Fatal(err)
			}
			wantBootAdmission(t, reply.Projection)
		})
	}
}

func wantBootAdmission(t *testing.T, view seam.TeamsProjection) {
	t.Helper()
	if len(view.Messages) != 1 || view.Messages[0].MessageID != "original" {
		t.Fatalf("expected one retained message: %+v", view)
	}
	deliveries := view.Deliveries["original"]
	if len(deliveries) != 2 || deliveries[0].DeliveryID != "a-id" || deliveries[1].DeliveryID != "b-id" ||
		deliveries[0].State != seam.TeamsDeliveryInterrupted || deliveries[1].State != seam.TeamsDeliveryInterrupted {
		t.Fatalf("boot lost or restarted deliveries: %+v", deliveries)
	}
}

func TestConcurrentExactSendsShareAdmissionAndWakeAttempts(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	store, _ := newProbeStore(t)
	store.SetStateChangeSink(nil)
	var logs bytes.Buffer
	store.log = slog.New(slog.NewTextHandler(&logs, nil))
	arrived := make(chan struct{}, 2)
	proceed := make(chan struct{})
	a, cmd, endpoint := broadcastFixture(store, func(ctx context.Context) (DirectorySnapshot, error) {
		arrived <- struct{}{}
		select {
		case <-ctx.Done():
			return DirectorySnapshot{}, ctx.Err()
		case <-proceed:
			return DirectorySnapshot{Revision: 2, ConfigRevision: 2, Members: []Member{sendFixtureMember("a"), sendFixtureMember("b")}}, nil
		}
	})
	req := MessageRequest{CommandID: string(cmd.CommandID), SenderID: string(endpoint.PrincipalID), Channel: ChannelBroadcast, Body: cmd.Body, RouteModel: cmd.RouteModel}
	type result struct {
		reply SendReply
		err   error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			reply, err := a.Send(ctx, req)
			results <- result{reply, err}
		}()
	}
	// Both requests miss the early replay lookup and reach route preparation.
	for range 2 {
		select {
		case <-arrived:
		case <-ctx.Done():
			t.Fatal("both sends must reach directory preparation")
		}
	}
	close(proceed)
	first, second := <-results, <-results
	if first.err != nil || second.err != nil || first.reply.Message.MessageID != second.reply.Message.MessageID {
		t.Fatalf("exact sends must share the same successful admission: %+v, %+v", first, second)
	}
	for _, r := range []result{first, second} {
		if len(r.reply.Deliveries) != 2 {
			t.Fatalf("send exposed a partial admission: %+v", r)
		}
	}
	for i, d := range first.reply.Deliveries {
		if second.reply.Deliveries[i].DeliveryID != d.DeliveryID {
			t.Fatalf("replay changed delivery identity: %+v, %+v", first, second)
		}
	}
	// The fixture has no conversation authority. Each attempted wake fails
	// there, so this counts attempts without calling a provider.
	if got := strings.Count(logs.String(), "msg=teams.wake_failed"); got != 2 {
		t.Fatalf("expected 2 wake attempts across both sends, got %d: %s", got, logs.String())
	}
	if got := strings.Count(logs.String(), "msg=teams.admitted"); got != 1 {
		t.Fatalf("expected one committed admission, got %d: %s", got, logs.String())
	}
}

func TestLegacyPartialAdmissionIsReadableButCannotReplay(t *testing.T) {
	ctx := context.Background()
	store, _ := newProbeStore(t)
	a, cmd, endpoint := broadcastFixture(store, nil)
	store.SetConversationStore(conversation.NewStore(store.homes, store.log))
	req := MessageRequest{CommandID: string(cmd.CommandID), SenderID: string(endpoint.PrincipalID), Channel: ChannelBroadcast, Body: cmd.Body, RouteModel: cmd.RouteModel}
	path := fileFor(admissionKey(req))
	for _, row := range []transcriptLine{
		{Kind: lineMessage, MessageID: "partial", CommandID: req.CommandID, SenderID: req.SenderID, Channel: req.Channel, Body: req.Body},
		{Kind: lineDelivery, MessageID: "partial", DeliveryID: "a", TargetAgentID: "a", State: string(DeliveryPending)},
		// A historical recovery can settle a delivery in an incomplete prefix.
		{Kind: lineDelivery, MessageID: "partial", DeliveryID: "a", TargetAgentID: "a", State: string(DeliveryInterrupted), Error: "delivery interrupted"},
	} {
		if err := store.homes.Files.AppendJSONL(path, row); err != nil {
			t.Fatal(err)
		}
	}
	host := NewHost(a, nil)
	view, err := host.Read(ctx, endpoint, seam.TeamsReadQuery{Channel: cmd.Channel, Limit: 100})
	if err != nil || len(view.Messages) != 1 || len(view.Deliveries["partial"]) != 1 {
		t.Fatalf("legacy history unreadable: %+v, %v", view, err)
	}
	if _, err := a.RecoverPending(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if _, err := host.Send(ctx, endpoint, cmd); !errors.Is(err, errAdmissionUnproven) {
		t.Fatalf("legacy prefix with a settlement replayed as a success: %v", err)
	}
}
