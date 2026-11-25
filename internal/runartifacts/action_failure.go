package runartifacts

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Receipts retain the originating safe cause, not just a generic failure flag.
// Do not expose executable arguments or transcript/body content.
func failedActionReceipt(receipt seam.RunArtifactsOpenReceipt, err error) seam.RunArtifactsOpenReceipt {
	receipt.State, receipt.ErrorCode = "failed", "artifact_action_failed"
	receipt.ErrorMessage = "The artifact action could not finish."
	receipt.ErrorRemedy = "Refresh artifacts and retry. If it persists, inspect the correlated action diagnostic."
	var typed seam.TypedError
	var typedPointer *seam.TypedError
	typedFound := errors.As(err, &typed)
	if !typedFound && errors.As(err, &typedPointer) && typedPointer != nil {
		typed, typedFound = *typedPointer, true
	}
	var pathError *os.PathError
	switch {
	case typedFound:
		receipt.ErrorCode = typed.UnderlyingCause.Type
		if receipt.ErrorCode == "" {
			receipt.ErrorCode = string(typed.Code)
		}
		receipt.ErrorMessage = typed.Message
	case errors.As(err, &pathError):
		receipt.ErrorCode = "artifact_file_operation_failed"
		receipt.ErrorMessage = pathError.Op + ": " + pathError.Err.Error()
		receipt.ErrorRemedy = "Check the configured editor executable and retained file access, then retry."
	case errors.Is(err, context.Canceled):
		receipt.ErrorCode, receipt.ErrorMessage = "artifact_action_cancelled", "The artifact action was cancelled."
	case errors.Is(err, context.DeadlineExceeded):
		receipt.ErrorCode, receipt.ErrorMessage = "artifact_action_timeout", "The artifact action timed out."
	default:
		// These are local artifact/review errors; scrub credentials and bound the summary.
		receipt.ErrorMessage = err.Error()
	}
	receipt.ErrorMessage, _ = diag.RedactOperatorSummary(receipt.ErrorMessage)
	receipt.ErrorMessage = strings.ToValidUTF8(receipt.ErrorMessage, "?")
	if len(receipt.ErrorMessage) > 1024 {
		receipt.ErrorMessage = string([]rune(receipt.ErrorMessage)[:min(256, len([]rune(receipt.ErrorMessage)))]) + "..."
	}
	switch receipt.ErrorCode {
	case "editor_unconfigured":
		receipt.ErrorRemedy = "Set an absolute editor executable in editor settings, then retry Open."
	case "review_diff_missing", "review_action_unavailable":
		receipt.ErrorRemedy = "Refresh artifacts and choose the current Diff action."
	}
	return receipt
}
