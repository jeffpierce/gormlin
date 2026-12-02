package review

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CodeCheckoutRemoved refuses landing or feedback on a worktree changeset whose
// task checkout is gone (the DAG worktree sweep removes a finished run's
// checkout after its age policy even with the changeset still open; the
// branch, and so every commit, stays). The captured diff is still readable.
const CodeCheckoutRemoved seam.Code = "ERR-REVIEW-CHECKOUT-REMOVED"

// checkoutRemoved is nil while the checkout folder exists. Otherwise it is the
// plain refusal naming the branch and its commit (removedCheckoutNotice), so the
// operator sees what to merge instead of a git error about a missing folder.
func (p Proposal) checkoutRemoved(ctx context.Context) error {
	if p.Worktree == nil {
		return nil
	}
	if _, err := os.Stat(p.Worktree.Path); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	notice := removedCheckoutNotice(ctx, p)
	if notice == "" {
		return nil
	}
	return seam.TypedError{Code: CodeCheckoutRemoved, Phase: seam.PhaseValidation, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: notice + " Landing it or asking for changes here needs that checkout; merge the branch with git instead.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/review", Type: "task_checkout_removed",
			Reason: fmt.Sprintf("branch=%s;path=%s", p.Worktree.Branch, p.Worktree.Path)}}
}
