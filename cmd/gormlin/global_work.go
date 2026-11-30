package main

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/depwait"
	"github.com/jeffpierce/gormlin/internal/diag"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// composedGlobalWorkReader keeps native Palace maintenance in the aggregate
// count without pretending it is conversation work. Its detail authority is
// the native Memory Bank index reader. When that reader cannot report, its
// runs are left out of the counts; the conversation work is still counted.
type composedGlobalWorkReader struct {
	conversation seam.GlobalWorkReader
	index        seam.PalaceIndexActivityReader
	log          *slog.Logger
	mu           sync.Mutex
	indexCause   string
}

func newGlobalWorkReader(conversation seam.GlobalWorkReader, index seam.PalaceIndexActivityReader, log *slog.Logger) seam.GlobalWorkReader {
	return &composedGlobalWorkReader{conversation: conversation, index: index, log: log}
}

func (r *composedGlobalWorkReader) GlobalWorkCounts(ctx context.Context) (seam.GlobalWorkCounts, error) {
	if r.conversation == nil {
		return seam.GlobalWorkCounts{}, fmt.Errorf("conversation global work reader is unavailable")
	}
	if r.index == nil {
		return seam.GlobalWorkCounts{}, fmt.Errorf("native Palace index activity reader is unavailable")
	}
	started := time.Now()
	counts, err := r.conversation.GlobalWorkCounts(ctx)
	if err != nil {
		return counts, err
	}
	indexStarted := time.Now()
	activity, err := r.index.ReadIndexActivity(ctx)
	indexElapsed := time.Since(indexStarted)
	depwait.Record(ctx, "global work: Palace index activity", indexElapsed)
	if total := time.Since(started); total >= time.Second && r.log != nil {
		// The observation itself does no I/O: what is left after the two lock
		// waits is the work, and each wait is named so the cause is the holder
		// it queued on, not "the palace index".
		work := indexElapsed.Milliseconds() - activity.StoreLockWaitMS - activity.IndexLockWaitMS
		if work < 0 {
			work = 0
		}
		r.log.Warn("global work read slow", "module", string(seam.ModulePalace), "total_ms", total.Milliseconds(),
			"conversation_work_ms", indexStarted.Sub(started).Milliseconds(), "palace_index_ms", work,
			"store_lock_wait_ms", activity.StoreLockWaitMS, "index_lock_wait_ms", activity.IndexLockWaitMS,
			"effect", "the top bar, the tray and every window read queued behind this one waited this long")
	}
	switch {
	case err != nil:
		cause := safeIndexActivityCause(err.Error())
		r.observeIndex(ctx, cause)
		counts.Issues = append(counts.Issues, seam.GlobalWorkIssue{Reader: "palace_index_activity", Cause: cause})
		return counts, nil
	case activity.Closing:
		// Shutdown remains unavailable even when it is an expected transition.
		counts.Issues = append(counts.Issues, seam.GlobalWorkIssue{Reader: "palace_index_activity", Cause: "activity reader is closing"})
		return counts, nil
	case !activity.Available || activity.Truncated:
		cause := "native Palace index activity is unavailable"
		r.observeIndex(ctx, cause)
		counts.Issues = append(counts.Issues, seam.GlobalWorkIssue{Reader: "palace_index_activity", Cause: cause})
		return counts, nil
	}
	r.observeIndex(ctx, "")
	for _, run := range activity.Runs {
		switch run.State {
		case "queued", "running", "stopping":
			counts.Running++
		case "interrupted", "failed", "unavailable":
			counts.Unobserved++
		}
	}
	return counts, nil
}

// observeIndex logs each change in whether Palace index runs are counted.
// The index reader records the exact fault on every read; this records its
// effect on the counts once per cause.
func (r *composedGlobalWorkReader) observeIndex(ctx context.Context, cause string) {
	if ctx.Err() != nil || r.log == nil {
		return
	}
	r.mu.Lock()
	previous := r.indexCause
	r.indexCause = cause
	r.mu.Unlock()
	switch {
	case cause == previous:
	case cause == "":
		r.log.Info("global work counts include Palace index runs again", "module", string(seam.ModulePalace),
			"previous_cause", previous)
	default:
		r.log.Warn("global work counts leave out Palace index runs", "module", string(seam.ModulePalace),
			"cause", cause, "effect", "the top bar and tray count conversation work only until the Palace index can be read")
	}
}

// Keep an operator-useful cause without exporting response bodies or credentials.
func safeIndexActivityCause(raw string) string {
	raw = strings.SplitN(raw, "\n", 2)[0]
	if i := strings.IndexAny(raw, "{<"); i >= 0 {
		raw = raw[:i] + "[content omitted]"
	}
	safe, _ := diag.RedactOperatorSummary(raw)
	safe = strings.TrimSpace(safe)
	if safe == "" {
		return "native Palace index activity is unavailable"
	}
	if len(safe) > 512 {
		safe = safe[:512]
		for !utf8.ValidString(safe) {
			safe = safe[:len(safe)-1]
		}
		safe += "."
	}
	return safe
}
