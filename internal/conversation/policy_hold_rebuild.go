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

const maxHoldFactsPerConversion = 20000

type interruptedStop struct{ Type, Message string }

// holdKeepsOperation reports whether an open hold owns the operation's turn.
func (s *Store) holdKeepsOperation(operationID string) bool {
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	return policyHolds.activeForOperation(seam.OpaqueID(operationID)) != nil
}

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
	order   []seam.OpaqueID
	lastAt  time.Time
	settled bool
}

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
	raws, candidates, transcriptBytes, err := readPolicyHoldFacts(ctx, files, conversationID)
	if err != nil {
		s.log.Warn("conversation policy hold rebuild refused", "module", "conversation", "conversation_id", conversationID,
			"candidate_count", candidates, "transcript_bytes_read", transcriptBytes, "cause", policyHoldRebuildCause(err))
		return err
	}
	holds, _, err := foldHoldFacts(raws)
	if err != nil {
		s.log.Warn("conversation policy hold rebuild refused", "module", "conversation", "conversation_id", conversationID,
			"candidate_count", candidates, "transcript_bytes_read", transcriptBytes, "cause", "policy_hold_facts_invalid")
		return err
	}
	s.log.Info("conversation policy hold rebuild lookup", "module", "conversation", "conversation_id", conversationID, "candidate_count", candidates, "transcript_bytes_read", transcriptBytes, "outcome", "holds_indexed")
	for _, h := range holds {
		if h.settled {
			continue
		}
		outcome, _, found, err := files.FindOperationOutcome(ctx, string(h.op))
		if err != nil {
			s.log.Warn("conversation policy hold rebuild refused", "module", "conversation", "conversation_id", conversationID,
				"park_id", h.id, "candidate_count", candidates, "transcript_bytes_read", transcriptBytes, "cause", policyHoldRebuildCause(err))
			return err
		}
		if found {
			if err := s.closeHoldFact(files, conversationID, h, "settled", outcome, "turn_already_finished"); err != nil {
				return err
			}
			continue
		}
		var adm AdmissionLine
		var hasAdmission, committed bool
		opCandidates := 0
		var opBytes int64
		err = readTranscriptEvidence(ctx, files, conversationID, "policy_hold_rebuild", transcriptIndexStrict, func(read *transcriptEvidenceRead) (visitErr error) {
			defer func() { opBytes = read.receipt.TranscriptBytesRead }()
			if err := read.iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByEvidence, Key: evidenceBadAcceptedIdentity}, func(loc transcriptIndexLocator) (bool, error) {
				if loc.OperationID == string(h.op) {
					return false, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
				}
				return true, nil
			}); err != nil {
				return err
			}
			return read.iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByOperation, Key: string(h.op)}, func(loc transcriptIndexLocator) (bool, error) {
				opCandidates++
				switch loc.Kind {
				case "admission":
					line, err := read.line(ctx, loc)
					if err != nil {
						return false, err
					}
					if !evidenceAcceptedIdentityValid(line) {
						return false, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
					}
					adm, hasAdmission = admissionEvidence(line), true
				case "message":
					publication, report, err := transcriptIndexCommittedMembership(ctx, read.pin, loc)
					read.add(report)
					if err != nil {
						return false, err
					}
					committed = committed || publication != 0
				}
				return true, nil
			})
		})

		if err != nil {
			s.log.Warn("conversation policy hold rebuild refused", "module", "conversation", "conversation_id", conversationID,
				"park_id", h.id, "candidate_count", opCandidates, "transcript_bytes_read", opBytes, "cause", policyHoldRebuildCause(err))
			return err
		}
		s.log.Info("conversation policy hold rebuild lookup", "module", "conversation", "conversation_id", conversationID,
			"park_id", h.id, "candidate_count", opCandidates, "transcript_bytes_read", opBytes, "outcome", map[bool]string{true: "committed", false: "open"}[committed])
		if committed {
			err = s.closeHoldFact(files, conversationID, h, "settled", "completed", "turn_already_finished")
		} else {
			stop := ""
			switch {
			case !hasAdmission:
				s.log.Error("conversation.policy_hold.admission_missing", "module", "conversation", "park_id", h.id,
					"operation_id", h.op, "conversation_id", conversationID)
				stop = holdStopAfterProviderStep
			case h.opened.Checkpoint == nil:
				stop = h.opened.StopCause
				if stop == "" {
					stop = holdStopAfterProviderStep
				}
			case h.active() != nil && h.active().Receipt.State == "resuming":
				stop = holdStopGrantInFlight
			default:
				stop = holdStopProcessEnded
			}
			err = s.closeStoppedHold(ctx, files, conversationID, h, adm, hasAdmission, stop)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func readPolicyHoldFacts(ctx context.Context, reader transcriptIndexReader, conversationID string) ([]json.RawMessage, int, int64, error) {
	var raws []json.RawMessage
	var candidates int
	var bytesRead int64
	err := readTranscriptEvidence(ctx, reader, conversationID, "policy_hold_rebuild", transcriptIndexStrict, func(read *transcriptEvidenceRead) error {
		defer func() { bytesRead = read.receipt.TranscriptBytesRead }()
		return read.iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByFact, Key: factPolicyHold}, func(loc transcriptIndexLocator) (bool, error) {
			candidates++
			line, err := read.line(ctx, loc)
			if err == nil {
				raws = append(raws, append(json.RawMessage(nil), line.Value...))
			}
			return err == nil, err
		})
	})
	return raws, candidates, bytesRead, err
}
func policyHoldRebuildCause(err error) string {
	var typed *transcriptIndexError
	if errors.As(err, &typed) {
		return string(typed.Cause)
	}
	return "transcript_evidence_unreadable"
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
