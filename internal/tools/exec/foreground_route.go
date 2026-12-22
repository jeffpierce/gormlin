package exec

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/pipetext"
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
	// Restart names the streams whose cursor is a restart point, not the
	// exact first omitted byte: a masked value earlier in the shown head
	// changed the text's length, so the cursor is the last point where the
	// shown text and the captured bytes still agree. Reading from it never
	// skips output; it may repeat some of what the result shows.
	Restart []seam.JobOutputSource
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
	if cursor, exact, ok := omittedCursor(preview, seam.JobStdout, preview.Stdout.String(), stdout); ok {
		route.StdoutCursor = add(cursor, "stdout_preview_cut")
		if !exact {
			route.Restart = append(route.Restart, seam.JobStdout)
			route.Causes = append(route.Causes, "stdout_restart_before_masked_value")
		}
	} else if preview.StdoutLimited {
		route.StdoutCursor = add(preview.cursorOf(seam.JobStdout, int64(preview.Stdout.Len())), "stdout_capture_limit")
	}
	if cursor, exact, ok := omittedCursor(preview, seam.JobStderr, preview.Stderr.String(), stderr); ok {
		route.StderrCursor = add(cursor, "stderr_preview_cut")
		if !exact {
			route.Restart = append(route.Restart, seam.JobStderr)
			route.Causes = append(route.Causes, "stderr_restart_before_masked_value")
		}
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
// truncated preview left out. raw is the stream as it was captured and shown
// is the text the model sees, which differs when Windows UTF-16 was decoded
// or a credential was masked. The decoded text is mapped back to source bytes
// exactly (pipetext.ProjectUTF16 gives each captured byte's share of it). A
// masked value changes the text's length, so when one lies in the shown head
// before the cut, the cursor is the last point where shown text and captured
// bytes agree and exact is false: reading from it never skips output and may
// repeat part of the head.
func omittedCursor(preview *foregroundOutput, source seam.JobOutputSource, raw, shown string) (cursor int64, exact, ok bool) {
	split, ok := splitPreview(shown)
	if !ok {
		return 0, false, false
	}
	prefix := len(split.head)
	if prefix < len(shown) && shown[prefix] == '\n' {
		prefix++ // the head's last line end was not shown, but it is not omitted text either
	}
	at, exact := rawOffsetOfShownPrefix(raw, shown, prefix)
	return preview.cursorOf(source, at), exact, true
}

// rawOffsetOfShownPrefix maps a byte count of shown text to the captured
// byte where the rest begins, and says whether that is exact.
func rawOffsetOfShownPrefix(raw, shown string, prefix int) (int64, bool) {
	if raw == shown {
		return int64(runeStartAtOrBefore(raw, prefix)), true // never start inside a character
	}
	projected, widths := pipetext.ProjectUTF16(raw, true)
	agree := 0
	for agree < len(projected) && agree < len(shown) && projected[agree] == shown[agree] {
		agree++
	}
	target, exact := prefix, true
	if prefix > agree {
		target, exact = agree, false
	}
	for target > 0 && target < len(projected) && !utf8.RuneStart(projected[target]) {
		target-- // never start inside a character
	}
	if widths == nil {
		return int64(target), exact
	}
	// Walk captured bytes until their projected text covers target. A byte
	// with no projected text (a code unit's second byte, a BOM) belongs to
	// the character before it, so it is consumed with that character.
	covered, at := 0, 0
	for at < len(raw) {
		if widths[at] == 0 {
			if target == 0 {
				break // nothing shown yet: start at the stream's first byte
			}
			at++ // the rest of the character before it, or a leading BOM
			continue
		}
		if covered+int(widths[at]) > target {
			break
		}
		covered += int(widths[at])
		at++
	}
	return int64(at), exact && covered == target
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
	for _, stream := range []struct {
		source seam.JobOutputSource
		cursor *int64
	}{{seam.JobStdout, r.StdoutCursor}, {seam.JobStderr, r.StderrCursor}} {
		if stream.cursor == nil {
			continue
		}
		restart := false
		for _, source := range r.Restart {
			restart = restart || source == stream.source
		}
		switch {
		case restart:
			fmt.Fprintf(&b, " %s's cursor %d is a restart point, not its first omitted byte: a value masked in the shown text changed its length, so reading from it may repeat lines this result shows but skips nothing.", stream.source, *stream.cursor)
		case *stream.cursor != r.Cursor:
			fmt.Fprintf(&b, " %s's omitted part starts at cursor %d.", stream.source, *stream.cursor)
		}
	}
	if r.GapCursor != nil {
		fmt.Fprintf(&b, " The first gap starts at cursor %d. A gap part's gap_reason is the first loss reason recorded for this job, not a cause for that gap; coverage.loss_reasons lists every reason recorded.", *r.GapCursor)
	}
	b.WriteString(" Pages end on a line end; stdout and stderr parts come in output order; text arrives as text_utf8 and only bytes that are not UTF-8 text as data_base64.")
	return b.String()
}

func routeDecision(routed, jobsOutputAvailable bool) string {
	switch {
	case routed:
		return "jobs_output_from_cursor"
	case jobsOutputAvailable:
		return "jobs_output_after_read"
	default:
		return "inline_complete"
	}
}
