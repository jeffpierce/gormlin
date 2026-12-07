package exec

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// outputRoute is where a foreground command's omitted output is read: the jobs
// tool's output action from an exact cursor in the job's output address space.
// It is named for every reason output was left out of the result (a preview
// cut, a capture limit, a gap, a read that stopped early), so nothing the
// result does not show is without a way to it.
type outputRoute struct {
	Cursor       int64  // the smallest of the cursors below: read from here and nothing is skipped
	StdoutCursor *int64 // first stdout byte the preview left out
	StderrCursor *int64
	GapCursor    *int64 // first gap; gap parts carry the job's first loss reason, not a per-gap cause
	ReadThrough  *int64 // where this result's own read stopped, when more was retained
	Causes       []string
}

func foregroundOutputRoute(preview *foregroundOutput, stdout, stderr string) (outputRoute, bool) {
	var route outputRoute
	add := func(cursor int64, cause string) *int64 {
		if len(route.Causes) == 0 || cursor < route.Cursor {
			route.Cursor = cursor
		}
		route.Causes = append(route.Causes, cause)
		return &cursor
	}
	if cursor, ok := omittedCursor(preview, seam.JobStdout, preview.Stdout.String(), stdout); ok {
		route.StdoutCursor = add(cursor, "stdout_preview_cut")
	} else if preview.StdoutLimited {
		route.StdoutCursor = add(preview.cursorOf(seam.JobStdout, int64(preview.Stdout.Len())), "stdout_capture_limit")
	}
	if cursor, ok := omittedCursor(preview, seam.JobStderr, preview.Stderr.String(), stderr); ok {
		route.StderrCursor = add(cursor, "stderr_preview_cut")
	} else if preview.StderrLimited {
		route.StderrCursor = add(preview.cursorOf(seam.JobStderr, int64(preview.Stderr.Len())), "stderr_capture_limit")
	}
	if len(preview.LossSpans) > 0 {
		route.GapCursor = add(preview.LossSpans[0].Start, "output_gap")
	}
	if preview.Truncated && preview.ReadThrough > 0 && !preview.StdoutLimited && !preview.StderrLimited {
		route.ReadThrough = add(preview.ReadThrough, "read_stopped_with_more_retained")
	}
	return route, len(route.Causes) > 0
}

// omittedCursor is the jobs output cursor of the first stream byte a
// truncated preview left out. shown is the stream as the model sees it, raw
// as it was captured. When they differ (Windows UTF-16 decoded, credentials
// masked) the cursor is the start of the preview's last, partly shown head
// line, found by counting line ends: it may repeat some shown text but never
// skips any that was not shown.
func omittedCursor(preview *foregroundOutput, source seam.JobOutputSource, raw, shown string) (int64, bool) {
	split, ok := splitPreview(shown)
	if !ok {
		return 0, false
	}
	prefix := len(split.head)
	if prefix < len(shown) && shown[prefix] == '\n' {
		prefix++ // the head's last line end was not shown, but it is not omitted text either
	}
	return preview.cursorOf(source, rawOffsetOfShownPrefix(raw, shown, prefix)), true
}

func rawOffsetOfShownPrefix(raw, shown string, prefix int) int64 {
	if raw == shown {
		return int64(prefix)
	}
	lines := strings.Count(shown[:prefix], "\n")
	at := 0
	for range lines {
		next := strings.IndexByte(raw[at:], '\n')
		if next < 0 {
			break
		}
		at += next + 1
	}
	return int64(at)
}

func (r outputRoute) marker(job seam.JobTarget, source seam.JobOutputSource) string {
	cursor := r.Cursor
	if source == seam.JobStdout && r.StdoutCursor != nil {
		cursor = *r.StdoutCursor
	} else if source == seam.JobStderr && r.StderrCursor != nil {
		cursor = *r.StderrCursor
	}
	return fmt.Sprintf("jobs action=output job_id=%s cursor=%d (see output_read_action)", job.JobID, cursor)
}

// readAction is the model-facing instruction for the route.
func (r outputRoute) readAction(job seam.JobTarget) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Read the output this result leaves out with the jobs tool: action=\"output\", job_id=%q, job_attempt_id=%q, cursor=%d, max_bytes up to %d; then repeat from next_cursor while has_more.",
		job.JobID, job.JobAttemptID, r.Cursor, seam.JobOutputQueryBytes)
	if r.StdoutCursor != nil && *r.StdoutCursor != r.Cursor {
		fmt.Fprintf(&b, " stdout's omitted part starts at cursor %d.", *r.StdoutCursor)
	}
	if r.StderrCursor != nil && *r.StderrCursor != r.Cursor {
		fmt.Fprintf(&b, " stderr's omitted part starts at cursor %d.", *r.StderrCursor)
	}
	if r.GapCursor != nil {
		fmt.Fprintf(&b, " The first gap starts at cursor %d. A gap part's gap_reason is the first loss reason recorded for this job, not a cause for that gap; coverage.loss_reasons lists every reason recorded.", *r.GapCursor)
	}
	b.WriteString(" Pages end on a line end; stdout and stderr parts come in output order; text arrives as text_utf8 and only bytes that are not UTF-8 text as data_base64.")
	return b.String()
}
