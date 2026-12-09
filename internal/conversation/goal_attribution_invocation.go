package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// invocationLine is the part of a transcript line that finding a child's first
// accepted invocation reads: the envelope identity, and the root fact and the
// admission fields. Message and result bodies are not decoded.
type invocationLine struct {
	Version        int                  `json:"version"`
	EntryID        string               `json:"entry_id"`
	Kind           string               `json:"kind"`
	ConversationID string               `json:"conversation_id"`
	TranscriptID   string               `json:"transcript_id"`
	OperationID    string               `json:"operation_id,omitempty"`
	Accepted       json.RawMessage      `json:"accepted,omitempty"`
	Origin         *seam.AcceptedOrigin `json:"origin,omitempty"`
	Fact           string               `json:"fact,omitempty"`
	Value          json.RawMessage      `json:"value,omitempty"`
}

func invocationOf(line transcriptFileLine) invocationLine {
	return invocationLine{Kind: line.Kind, OperationID: line.OperationID, Accepted: line.Accepted, Origin: line.Origin, Fact: line.Fact, Value: line.Value}
}

// goalChildInvocation resolves only the accepted invocation whose host-stamped
// origin matches the durable child admission. Later conversation turns are
// independent operations, not substitutes for that invocation.
//
// It needs the root fact and the admission lines, a few hundred bytes of a
// transcript that can be megabytes of message bodies. A transcript already
// parsed in this process is read from memory; otherwise the file is streamed
// and only the envelope, fact and admission lines are decoded, and nothing is
// kept open (the first version parsed the whole file into the open cache and
// then parsed it again strictly).
func (f *TranscriptFiles) goalChildInvocation(ctx context.Context, child seam.ChildAdmission) (seam.OpaqueID, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if transcriptEvidenceIndexReady {
		return indexedChildInvocation(ctx, f, child)
	}
	conversationID := string(child.Child.ConversationID)
	defer f.lockConv(conversationID, "goal_child_invocation")()
	path, transcriptID, err := f.path(conversationID)
	if err != nil {
		return "", err
	}
	fold := invocationFold{child: child}
	started := time.Now()
	if state := f.openState(conversationID); state != nil {
		for _, line := range state.ordered {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			if err := fold.add(invocationOf(line)); err != nil {
				return "", err
			}
		}
		noteTranscriptRead("goal_child_invocation", readAvoided, "open_parse", 0, time.Since(started))
		return fold.result()
	}
	read, err := scanTranscriptLines(path, transcriptID, func(lineNumber int, raw []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if kind := lineKind(raw); kind == "message" || kind == "result" {
			return nil
		}
		var line invocationLine
		if err := json.Unmarshal(raw, &line); err != nil {
			return fmt.Errorf("decode conversation transcript %q line %d: %w", transcriptID, lineNumber, err)
		}
		if line.Version != transcriptFileVersion || line.ConversationID != conversationID || line.TranscriptID != transcriptID || line.EntryID == "" {
			return fmt.Errorf("validate conversation transcript %q line %d: identity or format version mismatch", transcriptID, lineNumber)
		}
		return fold.add(line)
	})
	noteTranscriptRead("goal_child_invocation", readScanned, "", read, time.Since(started))
	if err != nil {
		return "", err
	}
	return fold.result()
}

// invocationFold walks a child's lines in order for the first invocation its
// admission names.
type invocationFold struct {
	child     seam.ChildAdmission
	found     seam.OpaqueID
	rootFound bool
}

func (w *invocationFold) add(line invocationLine) error {
	child := w.child
	if line.Kind == factKinds && line.Fact == factRoot {
		var root ConversationRoot
		if w.rootFound || json.Unmarshal(line.Value, &root) != nil || root.AdmissionCoverageVersion != 1 || root.StandingAgentID != string(child.Child.StandingAgentID) {
			return producerUnavailable("goal_child_admission_coverage_unavailable")
		}
		w.rootFound = true
	}
	if line.Kind != "admission" {
		return nil
	}
	if !w.rootFound {
		return producerUnavailable("goal_child_admission_coverage_unavailable")
	}
	if line.Origin == nil || (line.Origin.Kind == "work" && (line.Origin.Work == nil || line.Origin.Work.WorkOriginID == "")) {
		return producerUnavailable("goal_child_admission_origin_unavailable")
	}
	if line.Origin.Work == nil || line.Origin.Work.WorkOriginID != child.WorkOriginID {
		return nil
	}
	origin, work := line.Origin, line.Origin.Work
	var accepted seam.Accepted
	if json.Unmarshal(line.Accepted, &accepted) != nil || origin.Kind != "work" ||
		origin.ConversationID != child.Child.ConversationID || work.OriginKind != "child" ||
		work.OriginOperationID != child.OperationID || work.InvocationID == "" || work.Producer != child.Producer ||
		accepted.OperationID == "" || string(accepted.OperationID) != line.OperationID ||
		accepted.State != seam.AcceptanceAccepted || accepted.ConversationID != child.Child.ConversationID || accepted.StandingAgentID != child.Child.StandingAgentID {
		return producerUnavailable("goal_child_invocation_lineage")
	}
	// The versioned root proves all admissions since conversation creation
	// are retained in append order. Later work-origin invocations are not
	// the initial invocation, even if their timestamps move backwards.
	if w.found == "" {
		w.found = accepted.OperationID
	}
	return nil
}

func (w *invocationFold) result() (seam.OpaqueID, error) {
	if !w.rootFound || w.found == "" {
		return "", producerUnavailable("goal_child_invocation_not_retained")
	}
	return w.found, nil
}

func indexedChildInvocation(ctx context.Context, reader transcriptIndexReader, child seam.ChildAdmission) (seam.OpaqueID, error) {
	fold := invocationFold{child: child}
	var invocation seam.OpaqueID
	err := readTranscriptEvidence(ctx, reader, string(child.Child.ConversationID), "goal_child_invocation", transcriptIndexStrict, func(read *transcriptEvidenceRead) error {
		var firstAdmission int
		first := transcriptIndexQuery{Posting: transcriptIndexByKind, Key: "admission", Limit: 1}
		if err := read.iterate(ctx, first, func(loc transcriptIndexLocator) (bool, error) {
			read.receipt.SelectedEntries-- // This metadata check does not select the body.
			firstAdmission = loc.Ordinal
			return false, nil
		}); err != nil {
			return err
		}
		refs, err := read.ordered(ctx,
			transcriptIndexQuery{Posting: transcriptIndexByFact, Key: factRoot},
			transcriptIndexQuery{Posting: transcriptIndexByEvidence, Key: evidenceUnknownOrigin},
			transcriptIndexQuery{Posting: transcriptIndexByEvidence, Key: evidenceWorkOrigin(string(child.WorkOriginID))},
		)
		if err != nil {
			return err
		}
		if firstAdmission != 0 && (len(refs) == 0 || refs[0].Ordinal >= firstAdmission) {
			return producerUnavailable("goal_child_admission_coverage_unavailable")
		}
		for _, loc := range refs {
			line, err := read.line(ctx, loc)
			if err != nil {
				return err
			}
			if err := fold.add(invocationOf(line)); err != nil {
				return err
			}
		}
		invocation, err = fold.result()
		return err
	})
	if err != nil {
		return "", err
	}
	return invocation, nil
}
