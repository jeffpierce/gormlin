package message

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestKnownUnreadableChildGoalUsageAdvisoryOnlyForDirectInput(t *testing.T) {
	r := childRedispatchRig(t)
	var logs syncLogBuffer
	r.a.log = slog.New(slog.NewTextHandler(&logs, nil))
	goalID := r.goal.GoalID
	jobFile, err := r.goalJobs.Read(string(goalID))
	if err != nil {
		t.Fatal(err)
	}
	jobFile.Body = json.RawMessage(`[]`)
	if err := r.goalJobs.Write(jobFile); err != nil {
		t.Fatal(err)
	}
	owners, err := r.goals.GoalChildConversationGoals("child-conversation")
	if err != nil || !slices.Equal(owners, []seam.OpaqueID{goalID}) {
		t.Fatalf("owner lookup = %v, %v", owners, err)
	}
	if err := r.goals.RecordUnallocatedUsageAttempt(r.ctx, goalID, "probe", "child_goal_capture_unavailable"); err == nil {
		t.Fatal("fixture's known goal still accepts unallocated usage")
	}
	before := r.adapter.callCount()
	op := r.turn("child-conversation", "helper")
	r.a.activeWG.Wait()
	attempts := r.usage.attempts(op)
	views, err := r.usage.AttemptsByID(r.ctx, attempts)
	if r.adapter.callCount() != before+1 || err != nil || len(views) != 1 || views[0].Coverage != "complete" {
		t.Fatalf("direct send did not complete one provider request: attempts=%v views=%+v err=%v", attempts, views, err)
	}
	gap := logs.String()
	if !strings.Contains(gap, "message: child usage attribution gap for operator input") ||
		!strings.Contains(gap, "goal_id="+string(goalID)) || !strings.Contains(gap, "attempt_id="+string(attempts[0])) {
		t.Fatalf("missing exact gap log: %s", gap)
	}

	// Exercise attribution itself so the automatic input cannot pass this
	// check even if the earlier inbox hold is bypassed.
	job := &dispatchJob{op: &opState{operationID: "automatic-op", conversationID: "child-conversation"}}
	job.cmd.InboxBatch = []seam.InboxItem{
		{ItemID: "operator", Origin: seam.InboxOriginOperator},
		{ItemID: "automatic", Origin: seam.InboxOriginOperator, SourceRef: seam.InboxSourceReviewFeedback},
	}
	if err := r.a.attributeGoalUsage(r.ctx, job, "mixed-attempt"); err == nil {
		t.Fatal("mixed input proceeded despite the failed unallocated write")
	}
	t.Log("known owner stayed indexed with unreadable storage: direct send reached provider with gap receipt, mixed attribution failed")
}

type childOverflowStore struct {
	*childBoundaryInbox
	checkpoint *seam.ContextCheckpoint
	saves      int
}

func (s *childOverflowStore) LoadContextCheckpoint(context.Context, seam.ContextCheckpointTarget) (*seam.ContextCheckpoint, error) {
	return s.checkpoint, nil
}

func (s *childOverflowStore) SaveContextCheckpoint(_ context.Context, _ seam.ContextCheckpointTarget, cp seam.ContextCheckpoint) error {
	s.saves++
	s.checkpoint = &cp
	return nil
}

func TestChildBoundaryReprepareReusesOverflowCheckpoint(t *testing.T) {
	for _, mode := range []string{"completed", "rejected_again", "no_source"} {
		t.Run(mode, func(t *testing.T) {
			r := childRedispatchRig(t)
			store := &childOverflowStore{childBoundaryInbox: &childBoundaryInbox{goalAdmissionStore: r.store}}
			r.a.store = store
			var logs syncLogBuffer
			r.a.log = slog.New(slog.NewTextHandler(&logs, nil))
			const summary = "REQUESTS: Keep the retained work and finish the original task."
			limit := int64(16000)
			overflow := seam.NewContextOverflowError("test", seam.ContextOverflow{Provider: "anthropic", ProviderCode: "prompt_too_long",
				LimitTokens: &limit}, "context overflow")
			overflow.UnderlyingCause.ProviderStatus = "400"
			var compacted, retry *seam.DispatchRequest
			summaryCalls := 0
			adapter := &fakeAdapter{behavior: func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
				if req.Purpose == seam.PurposeContextCompaction {
					summaryCalls++
					if strings.Contains(req.Command.Input.Blocks[1].Text, "held feedback") {
						t.Fatal("undelivered input reached the summarizer")
					}
					if _, err := r.provide(ctx, req, sink); err != nil {
						return seam.DispatchOutcome{}, err
					}
					err := sink.Emit(seam.StreamEvent{EventType: seam.StreamContentDelta, Delta: &seam.Content{Blocks: seam.TextContent(summary).Blocks}})
					return seam.DispatchOutcome{StopReason: seam.StopReasonEndTurn}, err
				}
				if req.ContextCheckpointFact != nil && compacted == nil {
					compacted = &req // prepared before the late goal hold was seen
				}
				out, err := r.provide(ctx, req, sink)
				if err != nil {
					return out, err
				}
				if req.ContextCheckpointFact == nil || mode == "rejected_again" {
					return seam.DispatchOutcome{Failure: &overflow}, overflow
				}
				retry = &req
				return out, nil
			}}
			job, req, usage := claimChildRedispatch(t, r, adapter)
			req.RouteModel = &r.choice
			r.a.readModelWindow = func(context.Context, seam.RouteModelCoordinate) (*seam.UsageModelWindow, string) {
				return &seam.UsageModelWindow{InputTokenLimit: 100000}, ""
			}
			req.History.Conversation = seam.Conversation{ConversationID: req.Command.ConversationID,
				HeadID: req.Command.ConversationHeadID, Generation: req.Command.ExpectedConversationGeneration}
			if mode != "no_source" {
				req.History.Entries = []seam.TranscriptEntry{{MessageID: "earlier", ConversationGeneration: 1,
					Input: seam.TextContent(strings.Repeat("Earlier operator request. ", 75))}}
			} else {
				// Sequence zero is the accepted input, never a summary source.
				job.working.Turns[0] = seam.WorkingTurn{Role: seam.WorkingTurnUser, Content: req.Command.Input}
			}
			wakes := &childBoundaryAttribution{Runtime: r.goals}
			r.a.goalExecutions = wakes
			usage.afterBegin = func(context.Context) error {
				if store.checkpoint != nil {
					usage.afterBegin = nil
					wakes.onLookup = func() { r.apply("overflow-pause", seam.GoalPause) }
				}
				return nil
			}
			sink := newSequencedSink(&fakeSink{}, job.op.configRevision, job.op, job.cmd, "fixture")
			out, err := r.a.dispatchRecoveringOverflow(r.ctx, job, adapter, req, sink)
			if mode == "no_source" {
				if err == nil || out.Failure == nil || out.Failure.UnderlyingCause.Reason != "no_earlier_context" ||
					summaryCalls != 0 || store.saves != 0 || len(usage.effects) != 1 {
					t.Fatalf("overflow with no source: error=%v failure=%+v summaries=%d saves=%d effects=%v", err, out.Failure, summaryCalls, store.saves, usage.effects)
				}
				t.Log("provider overflow with no eligible source stopped before a summary or retry")
				return
			}
			if summaryCalls != 1 || store.saves != 1 || len(usage.effects) != 3 || compacted == nil ||
				!strings.Contains(logs.String(), "message: overflow checkpoint reprojected") {
				t.Fatalf("summaries=%d saves=%d effects=%v compacted=%t error=%v\n%s", summaryCalls, store.saves, usage.effects, compacted != nil, err, logs.String())
			}
			if mode == "rejected_again" {
				if err == nil || out.Failure == nil || out.Failure.UnderlyingCause.Type != "retry_rejected" {
					t.Fatalf("repeat overflow: %v, failure=%+v", err, out.Failure)
				}
				t.Log("second provider overflow was terminal after one saved summary")
				return
			}
			if err != nil || retry == nil || out.TerminalEventType != seam.StreamMessageCompleted {
				t.Fatalf("retry: result=%+v err=%v", out, err)
			}
			if retry.ContextBudget == nil || compacted.ContextBudget == nil ||
				*retry.ContextBudget != *compacted.ContextBudget || retry.ContextBudget.WindowTokens != limit ||
				retry.ContextCheckpointFact.ID != store.checkpoint.ID ||
				len(retry.History.Entries) == 0 || len(retry.History.Entries[0].Input.Blocks) == 0 ||
				!strings.Contains(retry.History.Entries[0].Input.Blocks[0].Text, summary) ||
				!strings.Contains(boundaryProviderText(*retry), "direct input") ||
				strings.Contains(boundaryProviderText(*retry), "held feedback") {
				t.Fatalf("retry changed checkpoint or budget, or carried the wrong text: budget=%+v, input=%q",
					retry.ContextBudget, boundaryProviderText(*retry))
			}
			checkChildBoundarySettlement(t, r, usage, 3)
			t.Logf("one paid summary and one save, checkpoint %s reprojected under the same %d-token budget", store.checkpoint.ID, limit)
		})
	}
}
