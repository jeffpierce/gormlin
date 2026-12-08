package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// conversationChildAuthority is persisted with the root, before the new
// conversation is visible. A nil Grant is a known helper with no authority,
// never evidence that the conversation is an ordinary operator conversation.
type conversationChildAuthority struct {
	WorkOriginID seam.OpaqueID               `json:"work_origin_id"`
	Grant        *seam.OperatorGrantSnapshot `json:"grant,omitempty"`
}

// ReadDelegatedConversationGrant stays within this profile and follows only
// committed rollover predecessors. Not finding or qualifying a known child's
// grant must not result in a fresh grant captured from current settings.
func (s *Store) ReadDelegatedConversationGrant(ctx context.Context, id seam.OpaqueID) (*seam.OperatorGrantSnapshot, bool, error) {
	seen := make(map[seam.OpaqueID]bool)
	var links *committedRollovers
	for id != "" && !seen[id] {
		seen[id] = true
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		files, err := s.archiveTranscriptView(id)
		if err != nil {
			return nil, false, operatorGrantTranscriptUnavailable(err)
		}
		root, predecessor, err := files.readGrantRoot(ctx, id)
		if sidecarCause(err) == transcriptIndexTailIncomplete {
			if repairErr := files.repairGrantTail(ctx, id); repairErr != nil {
				return nil, false, operatorGrantTranscriptUnavailable(repairErr)
			}
			root, predecessor, err = files.readGrantRoot(ctx, id)
		}
		if err != nil {
			return nil, false, preserveGrantReadCause(err)
		}
		if predecessor != "" {
			id = predecessor
			continue
		}
		if root.ChildAuthority != nil {
			child := root.ChildAuthority
			if child.WorkOriginID == "" || (child.Grant != nil && !child.Grant.Valid()) {
				return nil, true, errors.New("saved child conversation authority is inconsistent")
			}
			return child.Grant.Clone(), true, nil
		}
		if root.OperatorGrantCoverage == 1 && root.RolloverPredecessor == "" {
			return nil, false, nil
		}
		if links == nil {
			committed := readCommittedRollovers()
			links = &committed
		}
		if link, ok := links.successors[id]; ok {
			if err := rolloverLinkReadable(id, link); err != nil {
				return nil, false, operatorGrantLineageUnavailable(err)
			}
			if root.RolloverPredecessor != "" && link.Predecessor.ConversationID != root.RolloverPredecessor {
				return nil, false, operatorGrantLineageUnavailable(errors.New("saved conversation predecessor differs from its committed link"))
			}
			id = link.Predecessor.ConversationID
			continue
		}
		// If a recorded rollover was not loaded into the hub, verify the exact
		// retained link. A root written during rollover setup does not yet own
		// any independent permission, even if its first head already exists.
		if root.RolloverPredecessor != "" {
			_, _, predecessor, err := files.legacyDelegatedGrant(ctx, id)
			if err != nil {
				return nil, false, err
			}
			if predecessor != root.RolloverPredecessor {
				return nil, false, operatorGrantLineageUnavailable(errors.New("saved conversation predecessor cannot be qualified"))
			}
			id = root.RolloverPredecessor
			continue
		}
		if root.OperatorGrantCoverage != 0 {
			return nil, false, errors.New("unknown conversation grant coverage")
		}
		// Migration: pre-marker assignments live in the boot-loaded child
		// book, even if no provider turn was ever admitted.
		grant, known, err := s.legacyChildAssignmentGrant(id)
		if err != nil || known {
			return grant, known, err
		}
		grant, known, predecessor, err = files.legacyDelegatedGrant(ctx, id)
		if err != nil || known || predecessor == "" {
			return grant, known, err
		}
		id = predecessor
	}
	return nil, false, operatorGrantLineageUnavailable(errors.New("invalid grant conversation lineage"))
}

// repairGrantTail uses the writer's verified suffix repair under the same
// per-conversation writer ordering used by canonical appends.
func (f *TranscriptFiles) repairGrantTail(ctx context.Context, id seam.OpaqueID) error {
	writer, err := f.prepareTranscriptWriter(ctx, string(id), "conversation_grant_repair", false)
	if err != nil {
		return err
	}
	unlock := f.sidecarStateLock(string(id), "conversation_grant_repair", &writer.receipt.transcriptIndexReadReport)
	if err = writer.verify(); err == nil {
		err = writer.repairTail()
	}
	unlock()
	writer.close(err)
	return err
}

func (f *TranscriptFiles) readGrantRoot(ctx context.Context, id seam.OpaqueID) (ConversationRoot, seam.OpaqueID, error) {
	var root ConversationRoot
	var predecessor seam.OpaqueID
	err := readTranscriptEvidence(ctx, f, string(id), "conversation_grant_root", transcriptIndexStrict, func(read *transcriptEvidenceRead) error {
		return read.iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexAll, Limit: 1}, func(loc transcriptIndexLocator) (bool, error) {
			if loc.Kind == "message" || loc.Kind == "admission" || loc.Kind == "result" {
				return false, nil
			}
			line, err := read.line(ctx, loc)
			if err != nil {
				return false, err
			}
			if line.Kind == factKinds && line.Fact == factRoot {
				if err := json.Unmarshal(line.Value, &root); err != nil || root.StandingAgentID == "" {
					return false, errors.New("saved conversation grant root is unreadable")
				}
			} else if line.Kind == factKinds && line.Fact == factRollover {
				var rollover rolloverFact
				if err := json.Unmarshal(line.Value, &rollover); err != nil {
					return false, err
				}
				if err := rolloverLinkReadable(id, rollover.View); err != nil {
					return false, operatorGrantLineageUnavailable(err)
				}
				predecessor = rollover.View.Predecessor.ConversationID
			}
			return false, nil
		})
	})
	return root, predecessor, err
}

func (s *Store) legacyChildAssignmentGrant(id seam.OpaqueID) (*seam.OperatorGrantSnapshot, bool, error) {
	st, err := s.childStateEntry()
	if err != nil {
		return nil, false, operatorGrantChildRecordsUnavailable(err)
	}
	st.mu.Lock()
	var matched *seam.ChildAdmission
	for _, records := range []map[seam.OpaqueID]childOriginRecord{st.light, st.origins, st.recoveredOrigins} {
		for _, record := range records {
			admission := record.Admission
			if admission.Child.ConversationID != id {
				continue
			}
			if matched != nil && (matched.WorkOriginID != admission.WorkOriginID ||
				!reflect.DeepEqual(matched.OperatorGrant, admission.OperatorGrant)) {
				st.mu.Unlock()
				return nil, true, errors.New("more than one saved grant names this helper")
			}
			matched = &admission
		}
	}
	st.mu.Unlock()
	if matched == nil {
		return nil, false, nil
	}
	if err := checkPendingChildCaptureOrigin(st.root, matched.WorkOriginID); err != nil {
		return nil, true, operatorGrantChildRecordsUnavailable(err)
	}
	return matched.OperatorGrant.Clone(), true, nil
}

// Before the marker existed, child lineage was written in initial metadata
// before dispatch. Existing branches used "preserved" when created, not the
// child's "pending"/"explicit". Read only the bounded setup prefix; a large
// active history must not become an authority lookup cost per turn.
func (f *TranscriptFiles) legacyDelegatedGrant(ctx context.Context, id seam.OpaqueID) (*seam.OperatorGrantSnapshot, bool, seam.OpaqueID, error) {
	var grant *seam.OperatorGrantSnapshot
	var known bool
	var predecessor seam.OpaqueID
	var firstMeta, meta ConversationMeta
	childMeta := func() bool {
		return meta.ParentID != "" && (firstMeta.TitleSource == "pending" || firstMeta.TitleSource == "explicit")
	}
	const prefixBound = int64(128 << 10)
	err := readTranscriptEvidence(ctx, f, string(id), "legacy_conversation_grant", transcriptIndexStrict, func(read *transcriptEvidenceRead) error {
		seen := 0
		err := read.iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexAll, Limit: 32}, func(loc transcriptIndexLocator) (bool, error) {
			seen++
			if loc.Kind == "message" || loc.Kind == "result" {
				if loc.Offset+512 > prefixBound {
					return false, operatorGrantTranscriptUnavailable(errors.New("the transcript setup exceeds its read bound"))
				}
				known = childMeta()
				return false, nil
			}
			if loc.Offset+loc.Size > prefixBound {
				return false, operatorGrantTranscriptUnavailable(errors.New("the transcript setup exceeds its read bound"))
			}
			line, err := read.line(ctx, loc)
			if err != nil {
				return false, operatorGrantTranscriptUnavailable(err)
			}
			switch line.Kind {
			case factKinds:
				switch line.Fact {
				case factMeta:
					if err := json.Unmarshal(line.Value, &meta); err != nil {
						return false, operatorGrantTranscriptUnavailable(err)
					}
					if firstMeta.Revision == 0 {
						firstMeta = meta
					}
				case factRollover:
					var rollover rolloverFact
					if err := json.Unmarshal(line.Value, &rollover); err != nil {
						return false, operatorGrantLineageUnavailable(err)
					}
					if err := rolloverLinkReadable(id, rollover.View); err != nil {
						return false, operatorGrantLineageUnavailable(err)
					}
					predecessor = rollover.View.Predecessor.ConversationID
					return false, nil
				}
			case "admission":
				if line.Origin != nil && line.Origin.Work != nil && line.Origin.Work.OriginKind == "child" {
					grant, known = line.OperatorGrant.Clone(), true
					return false, nil
				}
			default:
				return false, operatorGrantTranscriptUnavailable(errors.New("the transcript setup has an unexpected line"))
			}
			return true, nil
		})
		if err != nil {
			return err
		}
		if predecessor != "" || known {
			return nil
		}
		if seen < 32 {
			known = childMeta()
			return nil
		}
		return operatorGrantTranscriptUnavailable(errors.New("the transcript setup exceeds its line bound"))
	})
	if err != nil {
		return nil, false, "", err
	}
	return grant, known, predecessor, nil
}

func preserveGrantReadCause(err error) error {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return err
	}
	return operatorGrantTranscriptUnavailable(err)
}

func operatorGrantTranscriptUnavailable(err error) error {
	return operatorGrantReadUnavailable("conversation_grant_transcript_unavailable",
		"Gormlin couldn't read the saved conversation transcript. No message was sent. Try again.", err)
}

func operatorGrantChildRecordsUnavailable(err error) error {
	return operatorGrantReadUnavailable("conversation_grant_child_records_unavailable",
		"Gormlin couldn't read the saved helper assignments. No message was sent. Try again.", err)
}

func operatorGrantLineageUnavailable(err error) error {
	return operatorGrantReadUnavailable("conversation_grant_lineage_unavailable",
		"Gormlin couldn't verify where this continued conversation came from. No message was sent. Try reopening the conversation.", err)
}

func operatorGrantReadUnavailable(kind, message string, err error) error {
	cause, _ := diag.RedactOperatorSummary(err.Error())
	return seam.TypedError{Code: seam.CodePolicyUnavailable, Phase: seam.PhaseValidation,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual,
		Presentation: seam.PresentationOperatorAttention, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "conversation.operator_grant", Type: kind, Message: cause}}
}
