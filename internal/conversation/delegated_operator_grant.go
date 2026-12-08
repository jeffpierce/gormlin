package conversation

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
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
	return s.readDelegatedConversationGrant(ctx, id, nil)
}

// ReadDelegatedTurnGrant qualifies the old result-only format only for a
// direct or queued operator message on the exact current authenticated GUI
// attachment. Host wakes cannot bootstrap operator authority from that format.
func (s *Store) ReadDelegatedTurnGrant(ctx context.Context, cmd seam.SendCommand) (*seam.OperatorGrantSnapshot, bool, error) {
	verify := func(owner string) error {
		if cmd.Origin == nil || cmd.Origin.Kind != "local-gui" || cmd.Origin.Work != nil ||
			(cmd.Origin.InboxOperator != nil && !*cmd.Origin.InboxOperator) ||
			cmd.Origin.ConversationID != cmd.ConversationID || string(cmd.StandingAgentID) != owner {
			return legacyOperatorGrantUnavailable()
		}
		current, err := s.CurrentSendAttachment(ctx, cmd.Origin.Endpoint, cmd.ConversationID)
		if err != nil {
			return err
		}
		if current != cmd.Origin.AttachmentCoordinate {
			return legacyOperatorGrantUnavailable()
		}
		return nil
	}
	return s.readDelegatedConversationGrant(ctx, cmd.ConversationID, verify)
}

func (s *Store) readDelegatedConversationGrant(ctx context.Context, id seam.OpaqueID, verifyLegacyOwner func(string) error) (*seam.OperatorGrantSnapshot, bool, error) {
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
		root, predecessor, err := files.readGrantRoot(id)
		if err != nil {
			return nil, false, operatorGrantTranscriptUnavailable(err)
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
				return nil, false, err
			}
			if root.RolloverPredecessor != "" && link.Predecessor.ConversationID != root.RolloverPredecessor {
				return nil, false, errors.New("saved conversation predecessor differs from its committed link")
			}
			id = link.Predecessor.ConversationID
			continue
		}
		// If a recorded rollover was not loaded into the hub, verify the exact
		// retained link. A root written during rollover setup does not yet own
		// any independent permission, even if its first head already exists.
		if root.RolloverPredecessor != "" {
			_, _, predecessor, err := files.legacyDelegatedGrant(ctx, id, nil)
			if err != nil {
				return nil, false, err
			}
			if predecessor != root.RolloverPredecessor {
				return nil, false, errors.New("saved conversation predecessor cannot be qualified")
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
		grant, known, predecessor, err = files.legacyDelegatedGrant(ctx, id, verifyLegacyOwner)
		if err != nil || known || predecessor == "" {
			return grant, known, err
		}
		id = predecessor
	}
	return nil, false, errors.New("invalid grant conversation lineage")
}

func (f *TranscriptFiles) readGrantRoot(id seam.OpaqueID) (ConversationRoot, seam.OpaqueID, error) {
	var root ConversationRoot
	path, transcriptID, err := f.path(string(id))
	if err != nil {
		return root, "", err
	}
	stream, _, err := openTranscriptScanStream(path)
	if err != nil {
		return root, "", err
	}
	defer stream.Close()
	// The first fact has fixed purpose and a bound. This is a prefix read,
	// even for a multi-gigabyte or compressed archived transcript.
	reader := bufio.NewReaderSize(stream, 4096)
	head, _ := reader.Peek(512)
	if kind := lineKind(head); kind == "message" || kind == "admission" || kind == "result" {
		return root, "", nil
	}
	var raw []byte
	for {
		chunk, err := reader.ReadSlice('\n')
		if len(raw)+len(chunk) > seam.MaxJournalPayload {
			return root, "", errors.New("saved conversation grant root exceeds its read bound")
		}
		raw = append(raw, chunk...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			if err != nil {
				return root, "", err
			}
			break
		}
	}
	line, err := decodeTranscriptLine(raw, 1, string(id), transcriptID)
	if err != nil {
		return root, "", err
	}
	if line.Kind == factKinds && line.Fact == factRollover {
		var fact rolloverFact
		if err := json.Unmarshal(line.Value, &fact); err != nil {
			return root, "", err
		}
		if err := rolloverLinkReadable(id, fact.View); err != nil {
			return root, "", err
		}
		return root, fact.View.Predecessor.ConversationID, nil
	}
	if line.Kind != factKinds || line.Fact != factRoot {
		return root, "", nil // legacy transcript: use bounded-line streaming below
	}
	err = json.Unmarshal(line.Value, &root)
	if err == nil && root.StandingAgentID == "" {
		err = errors.New("saved conversation grant has no standing agent")
	}
	return root, "", err
}

func (s *Store) legacyChildAssignmentGrant(id seam.OpaqueID) (*seam.OperatorGrantSnapshot, bool, error) {
	st, err := s.childStateEntry()
	if err != nil {
		return nil, false, err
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
		return nil, true, err
	}
	return matched.OperatorGrant.Clone(), true, nil
}

// Before the marker existed, child lineage was written in initial metadata
// before dispatch. Existing branches used "preserved" when created, not the
// child's "pending"/"explicit". Read only the bounded setup prefix; a large
// active history must not become an authority lookup cost per turn.
func (f *TranscriptFiles) legacyDelegatedGrant(ctx context.Context, id seam.OpaqueID, verifyLegacyOwner func(string) error) (*seam.OperatorGrantSnapshot, bool, seam.OpaqueID, error) {
	path, transcriptID, err := f.path(string(id))
	if err != nil {
		return nil, false, "", operatorGrantTranscriptUnavailable(err)
	}
	stream, _, err := openTranscriptScanStream(path)
	if err != nil {
		return nil, false, "", operatorGrantTranscriptUnavailable(err)
	}
	defer stream.Close()
	const prefixBound = 128 << 10
	reader := bufio.NewReaderSize(io.LimitReader(stream, prefixBound), 4096)
	var firstMeta, meta ConversationMeta
	var sawRoot, sawHead, sawModernAdmission bool
	legacyOwner := ""
	for number := 1; number <= 32; number++ {
		if err := ctx.Err(); err != nil {
			return nil, false, "", err
		}
		// Once setup is past, an ordinary legacy root already has affirmative
		// ownership evidence. Do not read the first user or assistant body.
		head, _ := reader.Peek(512)
		kind := lineKind(head)
		if sawRoot && sawHead && firstMeta.Revision != 0 && (kind == "message" ||
			(kind == "admission" && meta.ParentID == "")) {
			return nil, false, "", nil
		}
		if !sawRoot && !sawModernAdmission && legacyOwner != "" && meta.ParentID == "" && kind == "message" {
			return qualifiedLegacyOperatorGrant(verifyLegacyOwner, legacyOwner)
		}
		raw, err := reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) && len(raw) == 0 {
			break
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, false, "", operatorGrantTranscriptUnavailable(err)
		}
		if err != nil {
			// An incomplete or over-bound child is still a child. Its missing
			// grant must not permit a fresh standalone grant.
			if meta.ParentID != "" && (firstMeta.TitleSource == "pending" || firstMeta.TitleSource == "explicit") {
				return nil, true, "", nil
			}
			return nil, false, "", operatorGrantTranscriptUnavailable(errors.New("the transcript setup is incomplete or exceeds its read bound"))
		}
		line, err := decodeTranscriptLine(raw, number, string(id), transcriptID)
		if err != nil {
			return nil, false, "", operatorGrantTranscriptUnavailable(err)
		}
		switch line.Kind {
		case factKinds:
			switch line.Fact {
			case factRoot:
				sawRoot = true
			case factHead:
				sawHead = true
			case factMeta:
				if err := json.Unmarshal(line.Value, &meta); err != nil {
					return nil, false, "", operatorGrantTranscriptUnavailable(err)
				}
				if firstMeta.Revision == 0 {
					firstMeta = meta
				}
			case factRollover:
				var rollover rolloverFact
				if err := json.Unmarshal(line.Value, &rollover); err != nil {
					return nil, false, "", operatorGrantTranscriptUnavailable(err)
				}
				if err := rolloverLinkReadable(id, rollover.View); err != nil {
					return nil, false, "", err
				}
				return nil, false, rollover.View.Predecessor.ConversationID, nil
			}
		case "result":
			if !sawRoot && !sawModernAdmission {
				var result resultLineFacts
				if err := json.Unmarshal(line.Result, &result); err != nil {
					return nil, false, "", operatorGrantTranscriptUnavailable(err)
				}
				if result.StandingAgentID != "" {
					if legacyOwner != "" && legacyOwner != result.StandingAgentID {
						return nil, false, "", legacyOperatorGrantUnavailable()
					}
					legacyOwner = result.StandingAgentID
				}
			}
		case "admission":
			if line.Origin != nil && line.Origin.Work != nil && line.Origin.Work.OriginKind == "child" {
				return line.OperatorGrant.Clone(), true, "", nil
			}
			// Subsequent authenticated operator admissions do not erase the
			// original result-only owner's proof. An ambiguous work/host line
			// must never be interpreted as such an operator admission.
			if legacyOwner == "" || line.Origin == nil || line.Origin.Kind != "local-gui" ||
				line.Origin.Work != nil || (line.Origin.InboxOperator != nil && !*line.Origin.InboxOperator) {
				sawModernAdmission = true
			}
		}
	}
	if meta.ParentID != "" && (firstMeta.TitleSource == "pending" || firstMeta.TitleSource == "explicit") {
		return nil, true, "", nil
	}
	if sawRoot && sawHead && firstMeta.Revision != 0 {
		return nil, false, "", nil
	}
	if !sawRoot && !sawModernAdmission && legacyOwner != "" && verifyLegacyOwner != nil {
		return qualifiedLegacyOperatorGrant(verifyLegacyOwner, legacyOwner)
	}
	return nil, false, "", legacyOperatorGrantUnavailable()
}

func qualifiedLegacyOperatorGrant(verify func(string) error, owner string) (*seam.OperatorGrantSnapshot, bool, seam.OpaqueID, error) {
	if verify == nil {
		return nil, false, "", legacyOperatorGrantUnavailable()
	}
	return nil, false, "", verify(owner)
}

func legacyOperatorGrantUnavailable() error {
	return seam.TypedError{Code: seam.CodePolicyUnavailable, Phase: seam.PhaseValidation,
		Retryability: seam.RetryAfterUserAction, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual,
		Presentation: seam.PresentationUserAction, Message: "Gormlin could not verify the owner of this legacy conversation. Reopen it and send a message directly.",
		UnderlyingCause: seam.UnderlyingCause{Source: "conversation.operator_grant", Type: "legacy_conversation_owner_unqualified"}}
}

func operatorGrantTranscriptUnavailable(err error) error {
	cause, _ := diag.RedactOperatorSummary(err.Error())
	return seam.TypedError{Code: seam.CodePolicyUnavailable, Phase: seam.PhaseValidation,
		Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual,
		Presentation: seam.PresentationOperatorAttention, Message: "Gormlin couldn't read the saved conversation transcript. No message was sent. Try again.",
		UnderlyingCause: seam.UnderlyingCause{Source: "conversation.operator_grant", Type: "conversation_grant_transcript_unavailable", Message: cause}}
}
