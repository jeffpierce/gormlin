package tools

import "github.com/jeffpierce/gormlin/internal/seam"

// WithholdOnFailedCheck applies a family's final check (checkErr, the tab
// turned private while the call ran) to a dispatched call's result. A nil
// checkErr returns the result as it is.
//
// Otherwise the model reads only the check's refusal, but the call's unit
// event keeps what the dispatch reached: the dispatch's own failure kind and
// effect (a delivery that may have landed stays unknown, a success stays
// committed or observed), and its host-authored cause. A cause read from the
// withheld content is not kept, since that content is what the check hides;
// the check's cause stands in for it. Failure.Withheld records the check
// either way.
func WithholdOnFailedCheck(call ToolCall, result ToolResult, resultErr, checkErr error) (ToolResult, error) {
	if checkErr == nil {
		return result, resultErr
	}
	withheld := failureFromError(checkErr).Cause
	var kept Failure
	switch {
	case resultErr != nil:
		kept = *failureFromError(resultErr)
	case result.Failure != nil:
		kept = *result.Failure
	case result.IsError:
		kept = *resultFailure(call.Name, result)
		kept.Cause = withheld
	default:
		_, effect, _ := CallOutcome(call, result)
		kept = Failure{Kind: FailureTool, Effect: effect, Cause: withheld}
	}
	kept.Withheld = &withheld
	out := errorToolResultFromError(call.ID, checkErr)
	out.Failure = &kept
	return out, nil
}

// withheldFields is the record of a final check that withheld a result's
// content from the model (Failure.Withheld).
func withheldFields(c seam.Cause) (string, string) {
	c = ScrubCause(c)
	return string(c.Code), c.Type
}
