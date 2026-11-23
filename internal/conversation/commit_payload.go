package conversation

import (
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func validateCommitPayload(req CommitRequest) error {
	var terminal seam.Result
	if len(req.Result) == 0 {
		return errors.New("conversation commit requires its terminal result")
	}
	if err := json.Unmarshal(req.Result, &terminal); err != nil {
		return err
	}
	if req.ExpectedGeneration < 0 || req.OperationID == "" || req.ConversationID == "" ||
		string(terminal.OperationID) != req.OperationID || string(terminal.ConversationID) != req.ConversationID ||
		string(terminal.MessageID) != req.UserMessage.MessageID || string(terminal.Outcome) != req.Outcome ||
		string(terminal.Causal.CommandID) != req.CommandID {
		return errors.New("conversation commit result does not match its accepted operation and message")
	}
	response, err := json.Marshal(terminal.Response)
	if err != nil {
		return err
	}
	if !sameTranscriptJSON(response, req.AssistantMessage.Content) {
		return errors.New("conversation commit result differs from its retained assistant response")
	}
	return nil
}

func commitPublicationError(err error) error {
	var attempted *TranscriptAppendError
	if errors.As(err, &attempted) && attempted.MayHaveWritten {
		return uncertainCommitError(err)
	}
	return err
}

func uncertainCommitError(err error) error {
	return seam.TypedError{Code: seam.CodeDispatchJournalFailed, Phase: seam.PhaseCommit,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry,
		Presentation: seam.PresentationOperatorAttention, Message: "The reply finished, but saving it to the conversation could not be confirmed. The model was not run again; if the reply is missing, send the message again.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: "transcript_commit_uncertain", Message: err.Error()}}
}
