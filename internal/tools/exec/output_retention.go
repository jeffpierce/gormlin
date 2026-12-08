package exec

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type TextResultRetainer interface {
	RetainText(context.Context, string) (seam.ToolResultArtifactRef, error)
}

type outputRetention struct {
	Stdout     *seam.ToolResultArtifactRef
	Stderr     *seam.ToolResultArtifactRef
	ReadAction string
	Notice     string
}

// jobRouted means the omitted output is read from the job's retained output
// (output_read_action), so a spill that fails costs only the text copy.
func retainOutputStreams(ctx context.Context, retainer TextResultRetainer, stdout, stderr string, stdoutLimited, stderrLimited, jobRouted bool) outputRetention {
	var retained outputRetention
	var notices []string
	retained.Stdout, notices = retainOutputStream(ctx, retainer, "stdout", stdout, stdoutLimited, jobRouted, notices)
	retained.Stderr, notices = retainOutputStream(ctx, retainer, "stderr", stderr, stderrLimited, jobRouted, notices)
	retained.ReadAction = outputReadAction(retained.Stdout, retained.Stderr, false)
	retained.Notice = strings.Join(notices, " ")
	return retained
}

func retainOutputStream(ctx context.Context, retainer TextResultRetainer, channel, text string, captureLimited, jobRouted bool, notices []string) (*seam.ToolResultArtifactRef, []string) {
	previewOnly := "; only the bounded preview is available."
	if jobRouted {
		previewOnly = "; the job's retained output still has it (output_read_action)."
	}
	operationID := tools.ExecutionContextFrom(ctx).OperationID
	truncated := outputWasTruncated(text) || captureLimited
	if !truncated {
		cause := "within_preview_bounds"
		if text == "" {
			cause = "empty_output"
		}
		slog.InfoContext(ctx, "exec output retention decided", "module", "tools.exec", "operation_id", string(operationID),
			"decision", "inline", "cause", cause, "channel", channel, "output_bytes", len(text), "receipt", true)
		return nil, notices
	}
	cause := "preview_limit_exceeded"
	if captureLimited {
		cause = "capture_limit_exceeded"
	}
	if retainer == nil {
		slog.InfoContext(ctx, "exec output retention decided", "module", "tools.exec", "operation_id", string(operationID),
			"decision", "spill_unavailable", "cause", "result_store_unavailable", "channel", channel, "output_bytes", len(text), "receipt", true)
		notices = append(notices, "Complete "+channel+" could not be retained as a text artifact"+previewOnly)
		return nil, notices
	}
	if !utf8.ValidString(text) {
		text = strings.ToValidUTF8(text, "\uFFFD")
		notices = append(notices, channel+" contained invalid UTF-8; the retained text view uses replacement characters.")
	}
	ref, err := retainer.RetainText(ctx, text)
	if err != nil {
		failureCause := retentionErrorCause(err)
		slog.InfoContext(ctx, "exec output retention decided", "module", "tools.exec", "operation_id", string(operationID),
			"decision", "spill_failed", "cause", failureCause, "channel", channel, "output_bytes", len(text), "receipt", true)
		notices = append(notices, "Complete "+channel+" could not be retained as a text artifact (result store: "+failureCause+")"+previewOnly)
		return nil, notices
	}
	slog.InfoContext(ctx, "exec output retention decided", "module", "tools.exec", "operation_id", string(operationID),
		"decision", "spilled", "cause", cause, "channel", channel, "output_bytes", len(text), "artifact_uri", ref.URI,
		"artifact_size", ref.Size, "receipt", true)
	if captureLimited {
		notices = append(notices, "The "+channel+" capture reached its per-stream size limit; the artifact contains only captured output. Use the jobs output action to page any remaining retained bytes.")
	}
	return &ref, notices
}

func retentionErrorCause(err error) string {
	var objectErr *objects.Error
	if errors.As(err, &objectErr) {
		return objectErr.Code
	}
	return fmt.Sprintf("%T", err)
}

func outputReadAction(stdout, stderr *seam.ToolResultArtifactRef, jobsOutputAvailable bool) string {
	var parts []string
	if stdout != nil || stderr != nil {
		parts = append(parts, "Page each retained stream with mcp.read_result using its *_original_result reference; start at offset_bytes 0 and continue from next_offset until complete.")
	}
	if jobsOutputAvailable {
		parts = append(parts, "For output gaps, unknown tails, or data beyond the artifact size limit, read retained output with gormlin.jobs.output.v1 using this job_id/job_attempt_id and byte cursor.")
	}
	return strings.Join(parts, " ")
}
