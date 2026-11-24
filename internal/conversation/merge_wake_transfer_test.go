package conversation

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestMergeWakeTransferRetainsOneRunnableOwner(t *testing.T) {
	for _, variant := range []string{"pending", "claim_aborts_after_tag", "claim_entered", "claim_unknown_after_restart", "withdrawn"} {
		t.Run(variant, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			root := t.TempDir()
			h, err := homes.Open(root, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = h.Close() })
			oldFlight, oldFrames := processFlight, frameStore
			t.Cleanup(func() { processFlight, frameStore = oldFlight, oldFrames })
			var s *Store
			restart := func() {
				processFlight = &flightMemory{inbox: map[seam.OpaqueID]*inboxRecord{}, wakes: map[seam.OpaqueID]*wakeRecord{}}
				frameStore = &frameBook{byID: map[string][]seam.ConversationFrame{}, byKey: map[workFrameKey]seam.ConversationFrame{}}
				s = NewStore(h, nil)
				if err := s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
					t.Fatal(err)
				}
			}
			restart()
			former, err := createRootWithTitleSource(ctx, "former", "Submitting conversation", "manual")
			if err != nil {
				t.Fatal(err)
			}
			goal, err := createRootWithTitleSource(ctx, "goal-owner", "Goal conversation", "manual")
			if err != nil {
				t.Fatal(err)
			}
			cmd := seam.WakeCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, Source: former, ExpectedConfigRevision: 1,
				Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type",
					CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary},
				Input: seam.TextContent("Resolve the exact conflict")}
			entered, release := make(chan struct{}), make(chan struct{})
			blockOldClaim := false
			priorQualification := func(ctx context.Context, _ seam.ConversationCoordinate) error {
				if blockOldClaim {
					close(entered)
					select {
					case <-release:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				return nil
			}
			prior, disposition, err := s.AdmitMergeConflictWake(ctx, "principal", cmd, true, MergeWakeAttribution{}, priorQualification)
			if err != nil || disposition != "pending" {
				t.Fatalf("original publication: %q, %v", disposition, err)
			}
			cmd.Source = goal
			transfer := MergeWakeAttribution{Previous: former, TagOperationID: "saved-tag"}
			state := "active"
			var stopAtExposure bool
			var activeChecks int
			goalQualification := func(_ context.Context, coordinate seam.ConversationCoordinate) error {
				if coordinate != goal {
					t.Fatalf("qualified %v, want exact goal %v", coordinate, goal)
				}
				if state != "active" {
					return admissionConflict(state, "Goal fixture cannot admit a wake.")
				}
				activeChecks++
				if stopAtExposure && activeChecks == 2 {
					state = "stopping"
				}
				return nil
			}
			admit := func(want, cause string) seam.WakeAdmission {
				t.Helper()
				got, disposition, err := s.AdmitMergeConflictWake(ctx, "principal", cmd, true, transfer, goalQualification)
				if disposition != want || (cause == "" && err != nil) || (cause != "" && admissionErrorCause(err) != cause) {
					t.Fatalf("tagged publication: disposition %q, error %v, want %q / %q", disposition, err, want, cause)
				}
				return got
			}
			pending := func(where seam.ConversationCoordinate, want int) []seam.InboxItem {
				t.Helper()
				items, err := s.PrepareInboxStart(ctx, where.ConversationID)
				if err != nil || len(items) != want {
					t.Fatalf("pending at %s: %v, %v; want %d", where.StandingAgentID, items, err, want)
				}
				return items
			}
			disposition = mergeWakeTransferred
			switch variant {
			case "pending":
				state = "paused"
				admit("", "paused")
				pending(former, 0)
				pending(goal, 0)
				state = "active"
				// Stop lands after initial qualification. Preparation can land,
				// but no runnable replacement may cross the exposure check.
				stopAtExposure = true
				admit("", "stopping")
				pending(goal, 0)
				restart()
				admit("", "stopping")
				pending(former, 0)
				pending(goal, 0)
				state, stopAtExposure = "active", false
			case "claim_aborts_after_tag":
				batch := pending(former, 1)
				blockOldClaim = true
				wake := make(chan struct{}, 1)
				stopObserving := s.ObserveWorkChanges(func(change WorkChange) {
					if change == WorkChangeInbox {
						select {
						case wake <- struct{}{}:
						default:
						}
					}
				})
				defer stopObserving()
				done := make(chan error, 1)
				go func() {
					done <- s.claimInboxStart(ctx, claimCommand(former, batch), "racing-claim")
				}()
				select {
				case <-entered:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				admit("", "merge_wake_prior_claim_unsettled")
				pending(goal, 0)
				close(release)
				if err := <-done; admissionErrorCause(err) != "inbox_batch_changed" {
					t.Fatalf("old claim survived transfer fence: %v", err)
				}
				// Drive the retry from the same inbox event the DAG scanner
				// observes, including an event after the async abort settles.
				for {
					select {
					case <-wake:
					case <-ctx.Done():
						t.Fatal("the old claim aborted without waking the scanner")
					}
					_, got, err := s.AdmitMergeConflictWake(ctx, "principal", cmd, true, transfer, goalQualification)
					if err == nil && got == "pending" {
						break
					}
					if admissionErrorCause(err) != "merge_wake_prior_claim_unsettled" {
						t.Fatalf("retry after inbox notification: %q, %v", got, err)
					}
				}
				claimSettleWG.Wait()
			case "claim_entered", "claim_unknown_after_restart":
				batch := pending(former, 1)
				if err := s.claimInboxStart(ctx, claimCommand(former, batch), "won-claim"); err != nil {
					t.Fatal(err)
				}
				if variant == "claim_entered" {
					admit("", "merge_wake_prior_claim_unsettled")
					if err := s.settleInboxClaimAdmission(ctx, []seam.OpaqueID{prior.WorkOriginID}, "won-claim", true); err != nil {
						t.Fatal(err)
					}
					disposition = mergeWakePriorClaim
				} else {
					restart()
					disposition = mergeWakePriorUnknown
				}
			case "withdrawn":
				_, err := s.EditInbox(ctx, seam.InboxMutation{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: former.ConversationID},
					ItemID: prior.WorkOriginID, ExpectedRevision: 1}, true)
				if err != nil {
					t.Fatal(err)
				}
				if withdrawn := admit("withdrawn", ""); withdrawn.WorkOriginID != prior.WorkOriginID {
					t.Fatalf("withdrawal changed identity: %+v", withdrawn)
				}
				pending(former, 0)
				pending(goal, 0)
				return
			}

			moved := admit("pending", "")
			if moved.Destination != goal || moved.WorkOriginID == prior.WorkOriginID || moved.CommandID == prior.CommandID {
				t.Fatalf("incorrect transferred identity: %+v", moved)
			}
			replay, err := s.readJobWakeReplay(ctx, []seam.OpaqueID{goal.ConversationID}, moved.CommandID)
			if err != nil || replay.prepared == nil || replay.prepared.Transfer == nil ||
				replay.prepared.Transfer.Disposition != disposition || replay.prepared.Transfer.PriorItemID != prior.WorkOriginID {
				t.Fatalf("transfer evidence: %+v, %v", replay, err)
			}
			priorReplay, err := s.readJobWakeReplay(ctx, []seam.OpaqueID{former.ConversationID}, prior.CommandID)
			if err != nil || priorReplay.claimed != (disposition != mergeWakeTransferred) || priorReplay.withdrawn {
				t.Fatalf("transfer rewrote old claim or withdrawal evidence: %+v, %v", priorReplay, err)
			}
			pending(former, 0)
			pending(goal, 1)
			restart()
			if recovered := admit("pending", ""); !reflect.DeepEqual(recovered, moved) {
				t.Fatalf("replay minted a different wake: %+v", recovered)
			}
			pending(former, 0)
			batch := pending(goal, 1)
			if got := strings.Contains(batch[0].Content.Blocks[0].Text, "check for an existing resolution commit"); got != (disposition != mergeWakeTransferred) {
				t.Fatalf("wrong continuation content: %+v", batch[0].Content)
			}
			if err := s.claimInboxStart(ctx, claimCommand(goal, batch), "goal-claim"); err != nil {
				t.Fatal(err)
			}
			if err := s.settleInboxClaimAdmission(ctx, []seam.OpaqueID{moved.WorkOriginID}, "goal-claim", true); err != nil {
				t.Fatal(err)
			}
			admit("claimed", "")
			restart()
			admit("claimed", "")
			pending(former, 0)
			pending(goal, 0)
		})
	}
}
