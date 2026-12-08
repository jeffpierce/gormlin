package conversation

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A missing or torn history cannot prove that an earlier delivery was never
// claimed. Retained predecessors may be in either transcript home.
func (s *Store) strictInboxClaimHistory(ctx context.Context, id seam.OpaqueID, factName string) ([]json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	files, err := s.archiveTranscriptView(id)
	if err != nil {
		return nil, err
	}
	indexed, _, indexErr := readDeliveryIndex(ctx, files, string(id), "inbox_claim_history", transcriptIndexStrict, indexedClaimHistory(factName))
	if !deliveryIndexUnwired(indexErr) {
		return indexed, indexErr
	}
	defer files.lockConv(string(id), "inbox_claim_history")()
	path, transcriptID, err := files.path(string(id))
	if err != nil {
		return nil, err
	}
	began := time.Now()
	state, source, err := claimHistoryState(files, string(id), path, transcriptID)
	if err != nil {
		return nil, err
	}
	var out []json.RawMessage
	for _, line := range state.ordered {
		if line.Kind == factKinds && line.Fact == factName {
			out = append(out, append(json.RawMessage(nil), line.Value...))
		}
	}
	level := slog.LevelDebug
	if source != "kept" {
		level = slog.LevelInfo
	}
	slog.Default().Log(context.Background(), level, "conversation claim history read", "module", string(seam.ModuleConversation),
		"conversation_id", id, "fact", factName, "source", source, "lines", len(state.ordered), "facts", len(out),
		"elapsed_ms", time.Since(began).Milliseconds())
	return out, nil
}

// claimHistoryState is the parsed transcript claim facts are read from: the
// kept one, when the plain file exists and the state is sure of the file's
// tail, else a strict read of the file. Every goal wake reparsed the whole
// transcript here under the conversation lock: 2465 ms at 11:14:38 and
// 2985 ms at 11:39:15 PT on 2026-12-08 for the 468 MB main chat, with every
// other reader of that chat waiting (gormlin_bugs:654). The kept state holds
// the same lines: this process's appends add to it after their bytes are
// written, and a torn tail or a failed write marks it uncertain.
func claimHistoryState(files *TranscriptFiles, id, path, transcriptID string) (*transcriptFileState, string, error) {
	if _, statErr := os.Stat(path); statErr == nil {
		state, _, _, err := files.state(id)
		if err == nil && !state.tailUncertain {
			return state, "kept", nil
		}
	}
	state, err := readTranscriptFile(path, id, transcriptID, true)
	return state, "strict_reread", err
}

func indexedClaimHistory(factName string) func(*deliveryIndexRead) ([]json.RawMessage, error) {
	return func(r *deliveryIndexRead) ([]json.RawMessage, error) {
		var out []json.RawMessage
		err := r.iterate(transcriptIndexQuery{Posting: transcriptIndexByFact, Key: factName}, func(loc transcriptIndexLocator) (bool, error) {
			line, err := r.readLine(loc)
			if err != nil {
				return false, err
			}
			if line.Kind != factKinds || line.Fact != factName {
				return false, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
			}
			out = append(out, line.Value)
			return true, nil
		})
		return out, err
	}
}
func indexedRestoreItem(r *deliveryIndexRead, conversation string, metadata inboxIndexItem, q inboxQueueLine, root inboxIndexRoot, archived bool, uncertain error) (restoredInboxItem, error) {
	item := *q.Item
	item.ConversationID, item.Send = seam.OpaqueID(conversation), q.Send
	if item.Send != nil {
		item.Send.ExpectedCredentialReference = q.Credential
	}
	item.State, item.Cause = seam.InboxStateFailed, inboxDeliveryUnknown
	out := restoredInboxItem{item: item, replay: q.Replay}
	var possible, claim inboxIndexRef
	for i := len(metadata.Refs) - 1; i >= 0; i-- {
		ref := metadata.Refs[i]
		switch {
		case ref.Kind == "claim" && claim.Entry == "":
			claim = ref
		case (isIndexedMessage(ref) || ref.Kind == "admission") && possible.Entry == "":
			possible = ref
		}
	}
	switch {
	case archived:
		out.item.Cause = "conversation_archived"
	case metadata.Review != "":
		out.item.Cause = metadata.Review
	case q.Replay != nil && (!root.Rooted || !root.HasHead):
		out.item.Cause = "conversation_missing"
	case possible.Entry != "":
		out.item.OperationID, out.item.Boundary, out.item.Sequence = possible.Operation, possible.Boundary, possible.Sequence
	default:
		if claim.Entry != "" {
			aborted := false
			if q.Replay != nil {
				ref, err := readInboxPage[inboxIndexRef](r, inboxIndexKey("abort", claim.Claim))
				if err != nil {
					return out, err
				}
				aborted = ref.Entry != ""
			}
			if !aborted {
				out.item.OperationID, out.item.Boundary, out.item.Sequence = claim.Operation, claim.Boundary, claim.Sequence
				return out, nil
			}
		}
		if q.Replay != nil && q.Replay.Kind != "" && q.ItemID == item.ItemID && q.Send != nil && uncertain == nil {
			out.item.State, out.item.Cause = seam.InboxStatePending, ""
		}
	}
	return out, nil
}
