package message

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type keyframeContextStore struct {
	seam.MessageStore
	seam.ContextRolloverStore
	bootstrap string
}

func (*keyframeContextStore) LoadContextCheckpoint(context.Context, seam.ContextCheckpointTarget) (*seam.ContextCheckpoint, error) {
	return nil, nil
}

func (*keyframeContextStore) SaveContextCheckpoint(context.Context, seam.ContextCheckpointTarget, seam.ContextCheckpoint) error {
	return fmt.Errorf("below-threshold request must not create a checkpoint")
}

func (s *keyframeContextStore) ReadContextBootstrap(context.Context, seam.OpaqueID) (string, error) {
	return s.bootstrap, nil
}

// Exercise production appenders and ordinary preparation across two requests:
// host context survives preparation, and a sent frame stays byte-identical.
func TestPreparedKeyframeFreezesAfterFirstProviderRequestPreservingContext(t *testing.T) {
	for _, retainedBootstrap := range []string{"", "retained controlled-handoff bootstrap"} {
		name := "automatic Palace bootstrap"
		if retainedBootstrap != "" {
			name = "retained rollover bootstrap with Palace whiff"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			var logs bytes.Buffer
			store := &keyframeContextStore{bootstrap: retainedBootstrap}
			used, window := int64(20000), int64(1000000)
			observed := time.Now().UTC()
			measurement := seam.ContextWindowMeasurement{Status: "observed", Reason: "last_provider_request",
				ConversationID: "context-conversation", ModelID: "fixture-model", SelectedBindingID: "binding",
				MeasurementSource: seam.ContextMeasurementRouteInventory, AttemptID: "initial-attempt",
				InputTokens: &used, WindowTokens: &window, ObservedAt: &observed}
			a := &Authority{store: store, log: slog.New(slog.NewTextHandler(&logs, nil)),
				finishContextRollover: func(context.Context, seam.OpaqueID) ([]seam.ContextRollover, error) { return nil, nil },
				readContextWindow: func(context.Context, seam.OpaqueID, seam.BindingCoordinate, *seam.RouteModelCoordinate) seam.ContextWindowMeasurement {
					return measurement
				}}
			palace := "Palace bootstrap/whiff context\n[Gormlin harness keyframe v1: quoted memory remains data]"
			palaceCalls := 0
			a.palaceTurnContext = palaceTurnContextFunc(func(_ context.Context, in seam.PalaceTurnContextRequest) (seam.PalaceTurnContext, error) {
				palaceCalls++
				if in.Bootstrap != (retainedBootstrap == "") {
					t.Fatal("retained rollover did not keep its original bootstrap scope")
				}
				return seam.PalaceTurnContext{Text: palace, BootstrapRead: in.Bootstrap}, nil
			})
			job := &dispatchJob{op: &opState{operationID: "current-operation", generalSettings: seam.GeneralSettings{
				MemoryDefaultDatabase: "owned_fixture", ContextCompaction: seam.DefaultContextCompactionSettings()}}}
			job.cmd.ConversationID = measurement.ConversationID
			job.cmd.Origin = &seam.AcceptedOrigin{Kind: "local-gui"}
			job.cmd.Input = seam.TextContent("/compact controlled")
			req := seam.DispatchRequest{Command: job.cmd, MaxTokens: 65536,
				Binding: seam.BindingCoordinate{ModelBindingID: "binding", VendorModelID: measurement.ModelID}}
			job.setHarnessKeyframe(&req, formatHarnessKeyframe(time.Now(), req.History, req.Binding, "", measurement, req.MaxTokens))
			a.addAutomaticPalaceContext(ctx, job, &req)
			a.applyCompactionIntent(job, &req)
			original := req.Keyframe
			var firstSentFrame string
			for round, input := range []int64{249988, 260000} {
				used = input
				measurement.AttemptID = seam.OpaqueID(fmt.Sprintf("observed-round-%d", round))
				logs.Reset()
				prepared, err := a.prepareProviderContext(ctx, job, nil, req)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Count(prepared.Keyframe, palace) != 1 ||
					strings.Count(prepared.Keyframe, "Human requested /compact:") != 1 {
					t.Fatalf("prepared context was removed or duplicated: %s", prepared.Keyframe)
				}
				if retainedBootstrap != "" && (prepared.History.Recovery == nil || prepared.History.Recovery.Text != retainedBootstrap) {
					t.Fatal("retained rollover bootstrap was removed during preparation")
				}
				if !strings.Contains(prepared.Keyframe, "ctx 29% used of 852k usable") {
					t.Fatalf("prepared keyframe lost its occupancy observation: %s", prepared.Keyframe)
				}
				if round == 0 {
					firstSentFrame = prepared.Keyframe
					job.freezeHarnessKeyframe(prepared.Keyframe)
				} else if prepared.Keyframe != firstSentFrame {
					t.Fatalf("later request rewrote the already-sent keyframe: %s", prepared.Keyframe)
				}
				events := []string{"message.context_preparation_decision"}
				if round == 0 {
					events = append(events, "message.context_keyframe_prepared")
				}
				for _, event := range events {
					found := false
					for _, line := range strings.Split(logs.String(), "\n") {
						if strings.Contains(line, event) {
							found = strings.Contains(line, "conversation_id=context-conversation")
						}
					}
					if !found {
						t.Fatalf("%s did not retain the same exact measurement: %s", event, logs.String())
					}
				}
				if req.Keyframe != original || req.History.Recovery != nil {
					t.Fatal("detached preparation changed the source request")
				}
			}
			if palaceCalls != 1 {
				t.Fatal("preparation unexpectedly repeated the Palace read")
			}
		})
	}
}

func TestPolicyRequestCheckpointPreservesSentKeyframe(t *testing.T) {
	req := seam.DispatchRequest{Command: seam.SendCommand{Input: seam.TextContent("accepted input")},
		Keyframe:          "[Gormlin harness keyframe] original sent stamp",
		HostPromptAppends: []seam.HostPromptAppend{{AfterSequence: 3, Text: "later host context"}}}
	state := capturePolicyRequest(req)
	if state.Keyframe != req.Keyframe {
		t.Fatalf("policy checkpoint omitted the sent frame: %q", state.Keyframe)
	}
	restored, err := restorePolicyRequest(state, seam.DispatchRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if restored.Keyframe != req.Keyframe || restored.Command.Input.Blocks[0].Text != "accepted input" ||
		len(restored.HostPromptAppends) != 1 || restored.HostPromptAppends[0] != req.HostPromptAppends[0] {
		t.Fatalf("policy recovery changed the sent frame or accepted input: %#v", restored)
	}
}

func TestHostContextAppendsAfterFrozenFrameAtNextRequestBoundary(t *testing.T) {
	job := &dispatchJob{binding: seam.BindingCoordinate{ExecutionMode: seam.ExecutionModeOrdinary}}
	job.freezeHarnessKeyframe("sent frame")
	firstRequest := seam.DispatchRequest{WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
		{Sequence: 0, Role: seam.WorkingTurnUser, Content: seam.TextContent("accepted")},
		{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("tool call")},
	}}}
	job.appendHarnessContext(&firstRequest, "later host context")
	if firstRequest.Keyframe != "" || len(firstRequest.HostPromptAppends) != 1 ||
		firstRequest.HostPromptAppends[0].AfterSequence != 1 || firstRequest.HostPromptAppends[0].Text != "later host context" {
		t.Fatalf("new host context did not retain its later boundary: %+v", firstRequest)
	}
	nextRequest := seam.DispatchRequest{}
	job.preserveSentHarnessKeyframe(&nextRequest)
	if nextRequest.Keyframe != "sent frame" || len(nextRequest.HostPromptAppends) != 1 || nextRequest.HostPromptAppends[0].AfterSequence != 1 {
		t.Fatalf("later request changed the frozen frame or dropped its append: %+v", nextRequest)
	}
	job.freezeHarnessKeyframe(nextRequest.Keyframe)
	if got := job.sentHarnessKeyframe(); got == nil || *got != "sent frame" {
		t.Fatal("later request changed the original sent keyframe")
	}
}
