package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxHoldFactsPerConversion bounds the hold facts one conversation's rebuild
// folds. Reaching it is logged and fails the rebuild (so no operation with an
// unread hold is settled underneath it).
const maxHoldFactsPerConversion = 20000

type interruptedStop struct{ Type, Message string }

// holdKeepsOperation reports whether an open hold owns the operation's turn.
func (s *Store) holdKeepsOperation(operationID string) bool {
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	return policyHolds.activeForOperation(seam.OpaqueID(operationID)) != nil
}

// rebuildPolicyHolds settles historical open holds as interrupted. Four-homes
// makes running holds process-local: transcript facts are evidence, not grants
// to restart a previous process's provider work. Only a transcript whose
// summary names an open hold, or hold facts that do not fold, is opened.
func (s *Store) rebuildPolicyHolds(ctx context.Context, files *TranscriptFiles) error {
	if s.currentEndpoint == nil {
		return errors.New("conversation: policy hold rebuild needs the current endpoint")
	}
	entries, err := files.summaries(ctx)
	if err != nil {
		return err
	}
	var failed error
	for _, entry := range entries {
		if err = ctx.Err(); err != nil {
			return err
		}
		id, sum := entry.id, entry.sum
		var scanErr error
		switch {
		case sum.Unreadable != "":
			scanErr = errors.New(sum.Unreadable)
		case len(sum.OpenHolds) > 0 || sum.HoldsUnread != "":
			if files.openState(id) == nil {
				path, _, pathErr := files.path(id)
				bytes := int64(0)
				if pathErr == nil {
					bytes = transcriptFileBytes(path)
				}
				s.log.Info("conversation policy hold boot pass needs whole transcript projection", "module", "conversation",
					"conversation_id", id, "reason", "the summary keeps open hold ids but not ruling history or committed operation membership",
					"open_holds", len(sum.OpenHolds), "holds_unread", sum.HoldsUnread != "", "transcript_bytes", bytes,
					"effect", "folding hold history and terminal outcomes opens this transcript")
			}
			files.noteOpened(id, "policy_hold")
			scanErr = s.rebuildConversationHolds(ctx, files, id)
		}
		if scanErr != nil {
			s.log.Error("conversation.policy_hold.rebuild_failed", "module", "conversation", "conversation_id", id, "cause", scanErr.Error())
			failed = errors.Join(failed, scanErr)
		}
	}
	return failed
}

type foldedHold struct {
	id      seam.OpaqueID
	op      seam.OpaqueID
	opened  policyHoldOpened
	rulings map[seam.OpaqueID]*policyRulingFact
	// order lists ruling command ids by their latest fact in the transcript.
	order   []seam.OpaqueID
	lastAt  time.Time
	settled bool
}

// active is the hold's one unresolved ruling: the one whose fact was written
// last, by transcript order (the receipt's UpdatedAt is for display).
func (f *foldedHold) active() *policyRulingFact {
	for i := len(f.order) - 1; i >= 0; i-- {
		g := f.rulings[f.order[i]]
		switch g.Receipt.State {
		case "pending", "ready", "resuming", "cancel_requested":
			return g
		}
	}
	return nil
}

func foldHoldFacts(raws []json.RawMessage) (holds []*foldedHold, overrides map[seam.OpaqueID][]seam.PolicyRuleOverride, err error) {
	if len(raws) > maxHoldFactsPerConversion {
		return nil, nil, fmt.Errorf("conversation: %d policy hold facts exceed the rebuild bound of %d", len(raws), maxHoldFactsPerConversion)
	}
	byID, overrides := map[seam.OpaqueID]*foldedHold{}, map[seam.OpaqueID][]seam.PolicyRuleOverride{}
	for _, raw := range raws {
		var fact policyHoldFact
		if err = json.Unmarshal(raw, &fact); err != nil {
			return nil, nil, fmt.Errorf("conversation: decode policy hold fact: %w", err)
		}
		h := byID[fact.ParkID]
		switch fact.Kind {
		case holdFactOpened:
			if fact.Opened == nil || h != nil {
				return nil, nil, fmt.Errorf("conversation: policy hold %s has a malformed opened fact", fact.ParkID)
			}
			h = &foldedHold{id: fact.ParkID, op: fact.OperationID, opened: *fact.Opened, rulings: map[seam.OpaqueID]*policyRulingFact{}}
			byID[fact.ParkID] = h
			holds = append(holds, h)
		case holdFactRuling:
			if h == nil || fact.Ruling == nil {
				return nil, nil, fmt.Errorf("conversation: policy hold %s has a ruling fact without its hold", fact.ParkID)
			}
			id := fact.Ruling.Receipt.CommandID
			if _, seen := h.rulings[id]; seen {
				h.order = slices.DeleteFunc(h.order, func(o seam.OpaqueID) bool { return o == id })
			}
			h.order = append(h.order, id)
			h.rulings[id] = fact.Ruling
			if fact.Ruling.Override != nil {
				overrides[h.op] = append(overrides[h.op], *fact.Ruling.Override)
			}
		case holdFactSettled:
			if h == nil {
				return nil, nil, fmt.Errorf("conversation: policy hold %s has a settled fact without its hold", fact.ParkID)
			}
			h.settled = true
		default:
			return nil, nil, fmt.Errorf("conversation: policy hold %s has an unknown fact kind %q", fact.ParkID, fact.Kind)
		}
		if h != nil {
			h.lastAt = fact.At
		}
	}
	sort.SliceStable(holds, func(i, j int) bool { return holds[i].opened.Created.Before(holds[j].opened.Created) })
	return holds, overrides, nil
}

func (s *Store) rebuildConversationHolds(ctx context.Context, files *TranscriptFiles, conversationID string) error {
	raws, err := files.FactHistory(ctx, conversationID, factPolicyHold)
	if err != nil {
		return err
	}
	holds, overrides, err := foldHoldFacts(raws)
	if err != nil {
		return err
	}
	var results []TerminalResultLine
	var committed map[string]bool
	var admissions map[string]AdmissionLine
	for _, h := range holds {
		if h.settled {
			continue
		}
		// A previous hold of this operation may just have written its terminal
		// interruption. Observe it rather than publish a competing result.
		if results, committed, admissions, err = files.TerminalResults(ctx, conversationID); err != nil {
			return err
		}
		if err = s.rebuildOpenHold(ctx, files, conversationID, h, overrides[h.op], results, committed, admissions); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) rebuildOpenHold(ctx context.Context, files *TranscriptFiles, conversationID string, h *foldedHold,
	overrides []seam.PolicyRuleOverride, results []TerminalResultLine, committed map[string]bool, admissions map[string]AdmissionLine) error {
	op := string(h.op)
	for _, r := range results {
		if r.OperationID == op {
			var body struct {
				Outcome string `json:"outcome"`
			}
			_ = json.Unmarshal(r.Result, &body)
			return s.closeHoldFact(files, conversationID, h, "settled", body.Outcome, "turn_already_finished")
		}
	}
	if committed[op] {
		return s.closeHoldFact(files, conversationID, h, "settled", "completed", "turn_already_finished")
	}
	adm, hasAdmission := admissions[op]
	active := h.active()
	stop := ""
	switch {
	case !hasAdmission:
		s.log.Error("conversation.policy_hold.admission_missing", "module", "conversation", "park_id", h.id,
			"operation_id", op, "conversation_id", conversationID)
		stop = holdStopAfterProviderStep
	case h.opened.Checkpoint == nil:
		stop = h.opened.StopCause
		if stop == "" {
			stop = holdStopAfterProviderStep
		}
	case active != nil && active.Receipt.State == "resuming":
		stop = holdStopGrantInFlight
	}
	if stop != "" {
		return s.closeStoppedHold(ctx, files, conversationID, h, adm, hasAdmission, stop)
	}
	return s.closeStoppedHold(ctx, files, conversationID, h, adm, hasAdmission, holdStopProcessEnded)
}

func (s *Store) closeHoldFact(files *TranscriptFiles, conversationID string, h *foldedHold, state, outcome, cause string) error {
	err := files.AppendFact(context.Background(), conversationID, factPolicyHold, policyHoldFact{Kind: holdFactSettled, ParkID: h.id,
		OperationID: h.op, At: time.Now().UTC(), Settled: &policyHoldSettled{State: state, Outcome: outcome, Cause: cause}})
	if err != nil {
		return err
	}
	s.log.Info("conversation receipt", "module", "conversation", "receipt", true, "stage", "policy-hold-closed-at-boot",
		"park_id", h.id, "operation_id", h.op, "conversation_id", conversationID, "state", state, "outcome", outcome, "cause", cause)
	return nil
}

// closeStoppedHold settles a hold no ruling can be honored on: the turn gets
// an interrupted result whose cause names the stop, every unresolved ruling is
// settled, and the hold is closed with a settled fact. The result is written
// first, so a crash between the two leaves a hold the next boot only closes.
func (s *Store) closeStoppedHold(ctx context.Context, files *TranscriptFiles, conversationID string, h *foldedHold,
	adm AdmissionLine, hasAdmission bool, stop string) error {
	if hasAdmission {
		payload, err := interruptedResultPayload(conversationID, adm, interruptedStop{Type: stop, Message: holdStopMessage(stop)})
		if err != nil {
			return err
		}
		if _, err = files.AppendResult(ctx, conversationID, string(h.op), adm.Generation, payload, nil, nil); err != nil {
			return err
		}
	}
	if g := h.active(); g != nil {
		g.Receipt.State, g.Receipt.TerminalOutcome, g.Receipt.Cause, g.Receipt.UpdatedAt = "settled", "interrupted", stop, time.Now().UTC()
		if err := files.AppendFact(context.Background(), conversationID, factPolicyHold, policyHoldFact{Kind: holdFactRuling,
			ParkID: h.id, OperationID: h.op, At: time.Now().UTC(), Ruling: g}); err != nil {
			return err
		}
	}
	return s.closeHoldFact(files, conversationID, h, "settled", string(seam.OutcomeInterrupted), stop)
}
