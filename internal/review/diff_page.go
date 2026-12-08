package review

import (
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReviewDiffPageRows is the most diff rows one file read returns, and what a
// read that names no limit gets. It is the page's own step: the diff view shows
// 500 rows, then 2,000 more at a time (frontend/src/review/reviewDiffWindow.ts).
const ReviewDiffPageRows = 2000

// reviewDiffPageUnits bounds one file read's reply, in the UTF-16 code units
// the desktop shell counts. The shell refuses a message over 64 Mi units
// (internal/browser/cef/shell_channel.go); half of that leaves the bridge
// envelope room. A capture-bounded file cannot fill a full page past it.
const reviewDiffPageUnits = 32 << 20

// pagedFileReply puts the asked-for rows of diff on reply, never the whole
// retained diff, and refuses a page whose reply would not fit one message.
// The retained diff itself is only read.
func pagedFileReply(reply seam.ReviewReply, diff FileDiff, query seam.ReviewQuery) (seam.ReviewReply, error) {
	total, offset, limit := len(diff.Lines), query.Offset, query.Limit
	if limit == 0 {
		limit = ReviewDiffPageRows
	}
	if offset < 0 || offset > total || limit < 0 || limit > ReviewDiffPageRows {
		return seam.ReviewReply{}, invalidDiffPage(offset, query.Limit, total)
	}
	end := min(total, offset+limit)
	page := diff
	page.Lines, page.Offset, page.TotalLines = diff.Lines[offset:end:end], offset, total
	if page.Lines == nil {
		page.Lines = []seam.ReviewDiffLine{}
	}
	reply.Diff = &page
	raw, err := json.Marshal(reply)
	if err != nil {
		return seam.ReviewReply{}, err
	}
	if units := utf16Units(raw); units > reviewDiffPageUnits {
		return seam.ReviewReply{}, diffPageTooLarge(units, end-offset, offset, total)
	}
	return reply, nil
}

// utf16Units counts what the shell counts: one unit per character, two for a
// character outside the Basic Multilingual Plane.
func utf16Units(raw []byte) int {
	n := 0
	for len(raw) > 0 {
		r, size := utf8.DecodeRune(raw)
		raw = raw[size:]
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

func invalidDiffPage(offset, limit, total int) error {
	return seam.TypedError{Code: seam.Code("ERR-REVIEW-INVALID"), Phase: seam.PhaseValidation, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: fmt.Sprintf("That page of the diff does not exist: the file has %d rows and a page holds at most %d.", total, ReviewDiffPageRows),
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/review", Type: "review_diff_page_invalid",
			Reason: fmt.Sprintf("offset=%d;limit=%d;total_lines=%d;max_limit=%d", offset, limit, total, ReviewDiffPageRows)}}
}

func diffPageTooLarge(units, rows, offset, total int) error {
	return seam.TypedError{Code: seam.Code("ERR-REVIEW-DIFF-PAGE-TOO-LARGE"), Phase: seam.PhaseValidation, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: fmt.Sprintf("This page of the diff is %d UTF-16 units, over the %d-unit limit for one reply. Ask for fewer rows.", units, reviewDiffPageUnits),
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/review", Type: "review_diff_page_too_large",
			Reason: fmt.Sprintf("units=%d;limit_units=%d;rows=%d;offset=%d;total_lines=%d", units, reviewDiffPageUnits, rows, offset, total)}}
}

// staleDiffPage refuses a file read pinned to a snapshot the proposal no
// longer holds. Its rows would belong to another change, so the reader reloads
// the proposal; reading the same offset again cannot succeed.
func staleDiffPage(query seam.ReviewQuery, view seam.ReviewProposal) error {
	return seam.TypedError{Code: seam.Code("ERR-REVIEW-DIFF-STALE"), Phase: seam.PhaseValidation, Retryability: seam.RetryAfterUserAction,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: "This change was updated after it was opened, so these lines are no longer current. Reload the change to read its diff.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/review", Type: "review_diff_stale",
			Reason: fmt.Sprintf("expected_digest=%s;digest=%s;revision=%d;offset=%d", query.Digest, view.Digest, view.Revision, query.Offset)}}
}
