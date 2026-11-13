package main

import (
	"context"
	"log/slog"
	"sync/atomic"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// similarityReadWatch reports a similarity reader's configuration reads by
// transition: one Warn when reads start failing and one Info when they recover,
// so a failing authority is visible without a line per served read.
type similarityReadWatch struct {
	log     *slog.Logger
	reader  string
	failing atomic.Bool
}

func newSimilarityReadWatch(log *slog.Logger, reader string) *similarityReadWatch {
	return &similarityReadWatch{log: log, reader: reader}
}

// failed records one failed read and returns the refusal the projection sees. A
// read ended by the caller's own cancellation is returned as that cancellation
// and is not a failing authority.
func (w *similarityReadWatch) failed(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !w.failing.Swap(true) && w.log != nil {
		w.log.Warn("palace similarity configuration read failed", "module", string(seam.ModulePalaceSimilarity),
			"reader", w.reader, "effect", "built similarity state is kept and a rebuild is refused until the read succeeds",
			"cause", err)
	}
	return seam.TypedError{
		Code:    seam.CodeRouteUnavailable,
		Message: "The configuration could not be read, so the Palace similarity " + w.reader + " for a rebuild is not known.",
		UnderlyingCause: seam.UnderlyingCause{Source: string(seam.ModulePalaceSimilarity),
			Type: palacestore.CauseProjectionUnavailable, Message: w.reader + " configuration read failed"},
		CauseType: seam.RefusalDependencyUnavailable,
	}
}

// succeeded records one successful read and reports a recovery once.
func (w *similarityReadWatch) succeeded() {
	if w.failing.Swap(false) && w.log != nil {
		w.log.Info("palace similarity configuration read recovered", "module", string(seam.ModulePalaceSimilarity),
			"reader", w.reader)
	}
}
