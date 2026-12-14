package diag

import (
	"context"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type everyLevelKey struct{}

// LogDurable writes one INFO record whatever the log floor, with
// durable=true: the plain-record counterpart of Unit.MarkDurable. A retrying
// owner writes it when the work recovers after failed tries, naming what
// failed (Failure), so the cause of a failure that was retried and then
// cleared reaches the retained log at the WARN default too. Like a durable
// unit end it is never a Recent problems row.
func LogDurable(log *slog.Logger, msg string, args ...any) {
	logEveryLevel(log, slog.LevelInfo, msg, append(args, "durable", true))
}

// LogRetried writes one failure its owner tries again (a failed attempt, poll
// or post of a loop that runs it again) as one INFO line with will_retry=true,
// whatever the log floor: like a failed unit end inside a try, it is no ERROR,
// and its cause is never left out of the retained log. Never a Recent problems
// row. The owner's WARNs, at most one start-failing WARN and one give-up WARN
// per wait, are its own (LogRetryWarn).
func LogRetried(log *slog.Logger, msg string, args ...any) {
	logEveryLevel(log, slog.LevelInfo, msg, append(args, KeyWillRetry, true))
}

// LogRetryWarn writes a WARN of work that retries on its own, at most one
// start-failing WARN and one give-up WARN per wait, naming the last real
// failure. Like the retried lines it sums up (LogRetried), it is written
// whatever the log floor, so a floor above WARN (--log-level error) never
// keeps the details and drops the summary. It is a Recent problems row like
// any WARN.
func LogRetryWarn(log *slog.Logger, msg string, args ...any) {
	logEveryLevel(log, slog.LevelWarn, msg, args)
}

// RetriedFailure is a failure no unit ended failed with, such as a reply that
// answered and said no (cloud disabled, an HTTP 401), inside a try its owner
// makes again (WithRetry). It is kept as the try's last failure, as a failed
// unit end is, so the WARN its owner writes when it gives up names it, and it
// is written as one LogRetried line with unit_kind and the cause. Outside a
// try it does nothing and reports false: the caller's own lines report the
// failure as they always have.
func RetriedFailure(ctx context.Context, log *slog.Logger, msg, kind string, cause seam.Cause, args ...any) bool {
	scope := RetryScopeFrom(ctx)
	if !scope.active() {
		return false
	}
	cause = boundCause(cause)
	scope.keep(kind, cause, false)
	LogRetried(log, msg, append(args, slog.String(seam.KeyUnitKind, kind), causeGroup(cause))...)
	return true
}

func logEveryLevel(log *slog.Logger, level slog.Level, msg string, args []any) {
	if log == nil {
		log = slog.Default()
	}
	ctx := context.WithValue(context.Background(), everyLevelKey{}, true)
	log.Log(ctx, level, msg, args...)
}

// everyLevelRecord reports whether ctx came from LogDurable, LogRetried or
// LogRetryWarn (handler.go): the record is written whatever the floor.
func everyLevelRecord(ctx context.Context) bool {
	return ctx != nil && ctx.Value(everyLevelKey{}) != nil
}

// ErrorText is err's text for a log line, redacted and at most 512 bytes,
// followed by the text of each error it wraps that its own text leaves out,
// such as the file read under a typed startup failure whose message names
// only the step.
func ErrorText(err error) string {
	if err == nil {
		return ""
	}
	text := err.Error()
	var walk func(error, int)
	walk = func(e error, depth int) {
		var inner []error
		switch u := e.(type) {
		case interface{ Unwrap() []error }:
			inner = u.Unwrap()
		case interface{ Unwrap() error }:
			inner = []error{u.Unwrap()}
		}
		for _, w := range inner {
			if w == nil || depth > 8 {
				continue
			}
			if t := w.Error(); t != "" && !strings.Contains(text, t) {
				text += ": " + t
			}
			walk(w, depth+1)
		}
	}
	walk(err, 0)
	text, _ = RedactText(text)
	return boundText(strings.TrimSpace(text), maxValueBytes)
}
