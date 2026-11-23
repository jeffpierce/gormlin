package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A captured result used to carry the child's whole run in Response: every
// intermediate assistant block, tool call and tool result, hundreds of KB per
// child, a second copy of what the child's own transcript already holds. A
// result now carries what its readers use: the final answer (FinalAssistantContent,
// or, for a result captured before reports had references, the segment after the
// last tool block) and a ResponseKept reference naming the transcript entry that
// holds the run, with the counts delivery and fan-in describe it by.
//
// The cut is made only when the transcript is read first and holds exactly the
// run being cut: a result whose run cannot be found there stays whole.

// childResponseSlimMinBytes: a run smaller than this is not worth a reference.
const childResponseSlimMinBytes = 16 << 10

// childRunGoneNote is appended to a result read with its run when the transcript
// no longer holds it, so the reader is told rather than shown a short answer.
const childRunGoneNote = "The full run of this child is no longer kept; this is the final answer the result still holds."

// childRunSummary counts what a run held.
func childRunSummary(c *seam.Content) seam.ChildResponseKept {
	var k seam.ChildResponseKept
	if c == nil {
		return k
	}
	if raw, err := json.Marshal(c); err == nil {
		k.Bytes = len(raw)
	}
	k.Blocks = len(c.Blocks)
	for _, b := range c.Blocks {
		switch b.Type {
		case seam.ContentBlockToolUse:
			k.ToolCalls++
		case seam.ContentBlockToolResult:
			k.ToolResults++
		case seam.ContentBlockReasoning:
			k.ReasoningBlocks++
		case seam.ContentBlockText:
			k.TextBlocks++
		default:
			k.OtherBlocks++
		}
	}
	return k
}

// childRunSlimmable reports whether a result is one whose run may be replaced
// by a reference, before anything is read: it came from an executed operation,
// names its child's conversation, still holds a run, and the run is big.
func childRunSlimmable(obs seam.ChildResultObservation) bool {
	if obs.Response == nil || obs.ResponseKept != nil || obs.Child.ConversationID == "" || obs.Source.OperationID == "" {
		return false
	}
	if obs.Source.Kind != childSourceProvider && obs.Source.Kind != childSourceConversation {
		return false
	}
	raw, err := json.Marshal(obs.Response)
	return err == nil && len(raw) >= childResponseSlimMinBytes
}

// slimmedChildResult returns obs with its run replaced by the reference. The
// caller has checked that the transcript holds the run.
func slimmedChildResult(obs seam.ChildResultObservation) seam.ChildResultObservation {
	kept := childRunSummary(obs.Response)
	kept.ConversationID, kept.OperationID = obs.Child.ConversationID, obs.Source.OperationID
	out := obs
	out.ResponseKept = &kept
	out.Response = nil
	if obs.FinalAssistantReport == nil {
		// Before reports had references the final answer is the segment after the
		// last tool block of the run; it stays in Response for the readers that cut it.
		start := 0
		for i, b := range obs.Response.Blocks {
			if b.Type == seam.ContentBlockToolUse || b.Type == seam.ContentBlockToolResult {
				start = i + 1
			}
		}
		out.Response = &seam.Content{Blocks: append([]seam.ContentBlock(nil), obs.Response.Blocks[start:]...)}
	}
	return out
}

// slimCapturedResult is the capture-time cut: a new result is stored small from
// the start. The child's transcript is the Store's own (a child that just ended
// has it open, so the read is a lookup). A result that is not cut says why in
// the log at the decision point and stays whole.
func (s *Store) slimCapturedResult(ctx context.Context, obs seam.ChildResultObservation) seam.ChildResultObservation {
	if !childRunSlimmable(obs) || s == nil || s.transcriptFiles == nil {
		return obs
	}
	slim, err := s.verifiedSlimResult(ctx, s.transcriptFiles, obs)
	if err != nil {
		s.log.Info("conversation.child.result_run_not_moved", "module", "conversation", "result_id", safeLogID(obs.ResultID),
			"child_origin_id", safeLogID(obs.ChildWorkOriginID), "child_conversation_id", safeLogID(obs.Child.ConversationID),
			"operation_id", safeLogID(obs.Source.OperationID), "cause", err.Error(),
			"effect", "the result keeps its whole run in the job file")
		return obs
	}
	before, _ := json.Marshal(obs)
	after, _ := json.Marshal(slim)
	s.log.Info("conversation.child.result_run_in_transcript", "module", "conversation", "result_id", safeLogID(obs.ResultID),
		"child_origin_id", safeLogID(obs.ChildWorkOriginID), "child_conversation_id", safeLogID(obs.Child.ConversationID),
		"operation_id", safeLogID(obs.Source.OperationID), "blocks", slim.ResponseKept.Blocks, "run_bytes", slim.ResponseKept.Bytes,
		"result_bytes_before", len(before), "result_bytes_after", len(after),
		"effect", "the job file keeps the final answer and a reference; the whole run is read from the child's transcript")
	return slim
}

// verifiedSlimResult cuts obs only if the child's transcript (read through
// view) holds exactly the run in obs.Response.
func (s *Store) verifiedSlimResult(ctx context.Context, view *TranscriptFiles, obs seam.ChildResultObservation) (seam.ChildResultObservation, error) {
	_, answer, err := childOperationMessages(ctx, view, obs.Child.ConversationID, obs.Source.OperationID)
	if err != nil {
		return obs, err
	}
	if !messageHoldsContent(answer, obs.Response) {
		return obs, errors.New("the transcript's answer for this operation differs from the result's run")
	}
	return slimmedChildResult(obs), nil
}

// withChildRun returns obs with its whole run in Response, read from the
// child's transcript (live or archived). A result that was never cut comes back
// as it is. When the transcript no longer holds the run the reader gets the final
// answer and a plain note that the run is gone, and the log says why.
func (s *Store) withChildRun(ctx context.Context, obs seam.ChildResultObservation) seam.ChildResultObservation {
	if obs.ResponseKept == nil {
		return obs
	}
	kept := obs.ResponseKept
	started := time.Now()
	var view *TranscriptFiles
	if s != nil {
		view = s.transcriptFiles
	}
	_, answer, err := childOperationMessages(ctx, view, kept.ConversationID, kept.OperationID)
	var run seam.Content
	if err == nil {
		run, err = decodeContent(answer)
	}
	if err == nil {
		obs.Response = &run
		s.log.Debug("conversation.child.result_run_read", "module", "conversation", "result_id", safeLogID(obs.ResultID),
			"child_conversation_id", safeLogID(kept.ConversationID), "operation_id", safeLogID(kept.OperationID),
			"blocks", len(run.Blocks), "elapsed_ms", time.Now().Sub(started).Milliseconds())
		return obs
	}
	final := seam.Content{}
	if obs.Response != nil {
		final.Blocks = append(final.Blocks, obs.Response.Blocks...)
	} else if obs.FinalAssistantContent != nil {
		final.Blocks = append(final.Blocks, obs.FinalAssistantContent.Blocks...)
	}
	final.Blocks = append(final.Blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: childRunGoneNote})
	obs.Response = &final
	s.log.Warn("conversation.child.result_run_unavailable", "module", "conversation", "result_id", safeLogID(obs.ResultID),
		"child_conversation_id", safeLogID(kept.ConversationID), "operation_id", safeLogID(kept.OperationID), "cause", err.Error(),
		"effect", "the reader gets the final answer and a note that the whole run is no longer kept")
	return obs
}
