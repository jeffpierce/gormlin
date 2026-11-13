package main

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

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
	counts, err := r.conversation.GlobalWorkCounts(ctx)
	if err != nil {
		return counts, err
	}
	activity, err := r.index.ReadIndexActivity(ctx)
	switch {
	case err != nil:
		r.observeIndex(ctx, err.Error())
		return counts, nil
	case activity.Closing:
		// Shutdown, not a fault: the index service records it itself.
		return counts, nil
	case !activity.Available || activity.Truncated:
		r.observeIndex(ctx, "native Palace index activity is unavailable")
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
