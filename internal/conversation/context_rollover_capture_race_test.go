package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Exercise the real capture owner on either side of rollover preparation.
func TestRolloverPreparationCoordinatesCapture(t *testing.T) {
	for _, name := range []string{"capture-first", "preparation-first", "failed-write", "settlement-failure"} {
		settlementFailure := name == "settlement-failure"
		captureFirst, failedWrite := name == "capture-first" || settlementFailure, name == "failed-write"
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			fault := &captureSettlementFault{result: make(chan error, 1)}
			logger := slog.New(fault)
			h, err := homes.Open(root, logger)
			if err != nil {
				t.Fatal(err)
			}
			s := NewStore(h, logger)
			conv, origin, first, operation, command := seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID()
			fault.path, fault.jobID = filepath.Join(root, "jobs", string(origin)+".json"), string(origin)
			child := seam.ConversationCoordinate{ConversationID: conv, StandingAgentID: "agent"}
			parent := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: "parent", HeadID: seam.NewOpaqueID()}
			identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "principal", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
			accepted := func(op seam.OpaqueID) seam.Accepted {
				return seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: op}, ConversationID: conv, StandingAgentID: child.StandingAgentID, State: seam.AcceptanceAccepted, MessageID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID()}
			}
			firstAccepted, laterAccepted := accepted(first), accepted(operation)
			gui := seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: conv, Endpoint: seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"}}}
			for _, a := range []seam.Accepted{firstAccepted, laterAccepted} {
				if err = admitDispatchIntent(dispatchIntent{OperationID: string(a.OperationID), ConversationID: string(conv), CommandJSON: "{}", State: "completed", Accepted: a, Origin: gui}); err != nil {
					t.Fatal(err)
				}
				if _, err = storeJournalFrame(seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: conv}, OperationID: a.OperationID, EventKey: "accepted", SchemaVersion: seam.SchemaAccepted}); err != nil {
					t.Fatal(err)
				}
			}
			work.mu.Lock()
			work.origins[origin] = workOriginEntry{}
			work.invocations[origin] = []workInvocationStored{{OperationID: string(first), Invocation: seam.WorkInvocation{Accepted: firstAccepted}}}
			work.mu.Unlock()
			t.Cleanup(func() {
				work.mu.Lock()
				delete(work.origins, origin)
				delete(work.invocations, origin)
				work.mu.Unlock()
				journal.mu.Lock()
				delete(journal.intents, string(first))
				delete(journal.intents, string(operation))
				journal.mu.Unlock()
				frameStore.mu.Lock()
				delete(frameStore.byID, string(conv))
				delete(frameStore.byKey, workFrameKey{first, "accepted"})
				delete(frameStore.byKey, workFrameKey{operation, "accepted"})
				delete(frameStore.byKey, workFrameKey{operation, "result"})
				frameStore.mu.Unlock()
				hub.mu.Lock()
				delete(hub.rollovers, command)
				for i, id := range hub.rolloverOrder {
					if id == command {
						hub.rolloverOrder = append(hub.rolloverOrder[:i], hub.rolloverOrder[i+1:]...)
						break
					}
				}
				hub.mu.Unlock()
			})
			result := seam.Result{Envelope: seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: operation, CreatedAt: time.Now().UTC()}, ReceiptID: seam.NewOpaqueID(), Outcome: seam.OutcomeCompleted, Response: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "local result"}}}}
			raw, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = storeJournalFrame(seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: conv}, OperationID: operation, EventKey: "result", SchemaVersion: seam.SchemaResult, Payload: raw}); err != nil {
				t.Fatal(err)
			}
			if err = s.saveChildOrigin(childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: origin, Child: child, Destination: parent, Producer: identity}}); err != nil {
				t.Fatal(err)
			}
			stForSink, err := s.children()
			if err != nil {
				t.Fatal(err)
			}
			priorSink := stateSink.Load()
			visibilitySink := &captureProjectionSink{state: stForSink}
			s.SetStateChangeSink(visibilitySink)
			t.Cleanup(func() { stateSink.Store(priorSink) })
			entered, release := make(chan struct{}), make(chan struct{})
			producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error {
				if !captureFirst {
					close(entered)
					<-release
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if captureFirst {
				hub.mu.Lock()
				prior := hub.rolloverScanErr
				hub.rolloverScanErr = admissionProtocol("damaged_rollover", "Synthetic damaged rollover evidence. Authorization: Bearer sentinel-token")
				hub.mu.Unlock()
				_, captureErr := s.CaptureChildResult(ctx, producer, seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: origin, Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: operation, ReceiptID: result.ReceiptID}})
				hub.mu.Lock()
				hub.rolloverScanErr = prior
				hub.mu.Unlock()
				var evidenceErr rolloverEvidenceError
				if !errors.As(captureErr, &evidenceErr) || isPermanentChildCaptureRefusal(captureErr) {
					t.Fatalf("damaged rollover was not a retryable evidence error: %v", captureErr)
				}
				_, causeType, cause := childCaptureRefusalCause(captureErr)
				if causeType != "rollover_evidence_unavailable" || !strings.Contains(cause, "Synthetic damaged rollover") || strings.Contains(cause, "sentinel-token") {
					t.Fatalf("rollover diagnostic did not retain a redacted cause: %s %q", causeType, cause)
				}
				job, _, readErr := h.Jobs.ReadRetained(string(origin))
				var saved childOriginRecord
				if readErr != nil || json.Unmarshal(job.Body, &saved) != nil || len(saved.Results) != 0 || len(saved.CaptureRefusals) != 0 {
					t.Fatalf("uncertain rollover saved a result or refusal: %+v, %v", saved, readErr)
				}
			}
			resultCh := make(chan captureFixtureResult, 1)
			if settlementFailure {
				fault.armed.Store(true)
			}
			go func() {
				obs, err := s.CaptureChildResult(ctx, producer, seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: origin, Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: operation, ReceiptID: result.ReceiptID}})
				resultCh <- captureFixtureResult{obs, err}
			}()
			var got captureFixtureResult
			if captureFirst {
				got = <-resultCh
				if got.err != nil {
					t.Fatal(got.err)
				}
			} else {
				<-entered
				verification, verifyErr := h.Jobs.BeginDeleteVerification(string(origin))
				if verifyErr == nil {
					verification.Cancel()
					close(release)
					<-resultCh
					t.Fatal("deletion verification started while capture was in flight")
				}
			}
			if settlementFailure {
				// Capture has returned and job notices are delivered before it
				// returns, so an absent notice means the atomic write never committed.
				select {
				case faultErr := <-fault.result:
					if faultErr != nil {
						t.Fatal(faultErr)
					}
				default:
					t.Fatalf("capture returned without the committed %q notice for child job %s", capturePinnedReplaceNotice, origin)
				}
				if fault.settleFailed.Load() || !visibilitySink.seen.Load() {
					t.Fatal("atomic capture did not publish its unlocked result projection")
				}
				if err := os.Rename(fault.path+".settlement-fixture", fault.path); err != nil {
					t.Fatal(err)
				}
				job, _, readErr := h.Jobs.ReadRetained(string(origin))
				var retained childOriginRecord
				if readErr != nil || json.Unmarshal(job.Body, &retained) != nil || len(retained.Results) != 1 || retained.Results[0].ResultID != got.observation.ResultID || job.State != "done" {
					t.Fatalf("atomic capture did not preserve both result and state: %+v %v", retained.Results, readErr)
				}
				return
			}
			if failedWrite {
				checkFailedChildCapture(t, ctx, s, h, root, producer, origin, identity, child, parent, release, resultCh)
				return
			}
			hub.mu.Lock()
			hub.rollovers[command] = &rolloverRecord{view: seam.ContextRollover{CommandID: command, Phase: "started", SourceOperationID: operation}, start: seam.ContextRolloverStart{CommandID: command, SourceOperationID: operation}, preparing: true}
			hub.rolloverOrder = append(hub.rolloverOrder, command)
			hub.mu.Unlock()
			if err = s.PreparePendingContextRollovers(ctx); err != nil {
				t.Fatal(err)
			}
			if !captureFirst {
				close(release)
				got = <-resultCh
				if got.err != nil {
					t.Fatal(got.err)
				}
			}
			if !visibilitySink.seen.Load() {
				t.Fatal("capture projection was not invalidated after releasing child locks")
			}
			marker, ok := s.ChildResultCloseoutRollover(got.observation.ResultID)
			job, _, err := h.Jobs.ReadRetained(string(origin))
			if err != nil {
				t.Fatal(err)
			}
			var rec childOriginRecord
			if err = json.Unmarshal(job.Body, &rec); err != nil {
				t.Fatal(err)
			}
			if !ok || marker != command || len(rec.Results) != 1 || rec.Results[0].CloseoutRolloverCommandID != command {
				t.Fatalf("memory marker=%s/%v retained=%+v", marker, ok, rec.Results)
			}
			reopened, err := homes.Open(root, nil)
			if err != nil {
				t.Fatal(err)
			}
			cold, _, err := reopened.Jobs.ReadRetained(string(origin))
			var coldRec childOriginRecord
			if err != nil || json.Unmarshal(cold.Body, &coldRec) != nil || len(coldRec.Results) != 1 || coldRec.Results[0].ResultID != got.observation.ResultID {
				t.Fatalf("cold child result: %+v, %v", coldRec.Results, err)
			}
			if captureFirst {
				other := identity
				other.ResourceID = seam.NewOpaqueID()
				otherProducer, producerErr := s.NewWorkProducer(ctx, other, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
				if producerErr != nil {
					t.Fatal(producerErr)
				}
				_, wrongOwnerErr := s.CaptureChildResult(ctx, otherProducer, seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: origin, Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: operation, ReceiptID: result.ReceiptID}})
				var wrongOwner seam.TypedError
				if !errors.As(wrongOwnerErr, &wrongOwner) || wrongOwner.UnderlyingCause.Type != "child_result_producer_mismatch" {
					t.Fatalf("another producer replayed a captured result: %v", wrongOwnerErr)
				}
				st, stateErr := s.children()
				if stateErr != nil {
					t.Fatal(stateErr)
				}
				st.mu.Lock()
				delete(st.results, got.observation.ResultID)
				st.mu.Unlock()
				reconciled, reconcileErr := s.CaptureChildResult(ctx, producer, seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: origin, Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: operation, ReceiptID: result.ReceiptID}})
				if reconcileErr != nil || reconciled.ResultID != got.observation.ResultID {
					t.Fatalf("retained result was not reconciled after missing projection: %+v %v", reconciled, reconcileErr)
				}
				hub.mu.Lock()
				prior := hub.rolloverScanErr
				hub.rolloverScanErr = admissionProtocol("damaged_rollover", "Synthetic damaged rollover replay evidence.")
				hub.mu.Unlock()
				_, replayErr := s.CaptureChildResult(ctx, producer, seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: origin, Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: operation, ReceiptID: result.ReceiptID}})
				hub.mu.Lock()
				hub.rolloverScanErr = prior
				hub.mu.Unlock()
				var evidenceErr rolloverEvidenceError
				if !errors.As(replayErr, &evidenceErr) || isPermanentChildCaptureRefusal(replayErr) {
					t.Fatalf("replay ignored uncertain rollover evidence: %v", replayErr)
				}
				job, _, err = h.Jobs.ReadRetained(string(origin))
				if err != nil || json.Unmarshal(job.Body, &rec) != nil || len(rec.CaptureRefusals) != 0 {
					t.Fatalf("uncertain replay saved a refusal: %+v, %v", rec.CaptureRefusals, err)
				}
			}
		})
	}
}
