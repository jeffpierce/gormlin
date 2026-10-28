package library

import (
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func validateAnswerPalace(candidate seam.BrowserAnswerPalaceSave, settling bool) error {
	if candidate.AnswerID == "" || candidate.Source.ConversationID == "" || candidate.Source.OperationID == "" || candidate.Source.MessageID == "" || candidate.Database == "" {
		return fmt.Errorf("browser answer palace: incomplete immutable identity")
	}
	if len(candidate.AnswerID) > 256 || len(candidate.Database) > 256 || len(candidate.ErrorCode) > 256 || len(candidate.Error) > 4096 {
		return fmt.Errorf("browser answer palace: identity or failure metadata is too large")
	}
	if settling {
		switch candidate.State {
		case answerPalaceStatePending:
			if candidate.Receipt != nil {
				return fmt.Errorf("browser answer palace: pending settlement cannot carry a saved receipt")
			}
		case answerPalaceStateSaved:
			if err := validateReceipt(candidate); err != nil {
				return err
			}
		case answerPalaceStateFailed, answerPalaceStateUnavailable:
			if candidate.Receipt != nil {
				return fmt.Errorf("browser answer palace: failed settlement cannot carry a saved receipt")
			}
			if candidate.ErrorCode == "" && candidate.Error == "" {
				return fmt.Errorf("browser answer palace: failed settlement needs a bounded cause")
			}
		default:
			return fmt.Errorf("browser answer palace: invalid settlement state %q", candidate.State)
		}
	} else if candidate.State != answerPalaceStateUnsaved && candidate.State != answerPalaceStatePending && candidate.State != answerPalaceStateSaved && candidate.State != answerPalaceStateFailed && candidate.State != answerPalaceStateUnavailable {
		return fmt.Errorf("browser answer palace: invalid retained state %q", candidate.State)
	}
	return nil
}

func validateReceipt(candidate seam.BrowserAnswerPalaceSave) error {
	r := candidate.Receipt
	if r == nil || r.MemoryID <= 0 || r.ReceiptID == "" || len(r.ReceiptID) > 256 || r.SavedAt == "" || r.VerifiedAt == "" {
		return fmt.Errorf("browser answer palace: saved settlement lacks a coherent Palace receipt")
	}
	savedAt, err := time.Parse(time.RFC3339Nano, r.SavedAt)
	if err != nil || savedAt.IsZero() {
		return fmt.Errorf("browser answer palace: receipt saved_at is invalid")
	}
	verifiedAt, err := time.Parse(time.RFC3339Nano, r.VerifiedAt)
	if err != nil || verifiedAt.IsZero() || verifiedAt.Before(savedAt) {
		return fmt.Errorf("browser answer palace: receipt verified_at is invalid")
	}
	return nil
}
