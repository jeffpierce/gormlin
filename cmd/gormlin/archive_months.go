package main

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// startArchiveMonthMover files what earlier versions archived flat into month folders (ruling gormlin:198):
// jobs/archive/<kind>/ into jobs/archive/<kind>/<YYYY-MM>/ (jobfiles archive_month_move.go), then
// transcripts/archive/ into transcripts/archive/<YYYY-MM>/ (conversation archive_month_move.go). It runs once per
// start in the background after host publish, one item at a time with a rest between items. Each mover logs one receipt
// ("jobs archive filed by month", "conversation archive filed by month"). Nothing waits for it: every reader also
// looks in the flat folders, so a start that stops half way just leaves the rest for the next one.
//
// Finished command jobs are left flat: the storage sweep deletes them (gormlin:199) and nothing else reads them, so
// moving the ~17,000 an earlier version archived would only be renames the sweep then undoes.
func (w *windowStartup) startArchiveMonthMover(c *normalComposition) {
	jobs, store := c.d.homes.Jobs, w.store
	w.afterPublishTask("archive_month_mover", func() {
		if jobs != nil {
			if _, err := jobs.MoveArchiveIntoMonths(w.ctx, seam.StorageKindCommand); err != nil {
				w.log.Info("jobs archive not filed by month this start", "module", "jobs", "cause", err.Error(),
					"effect", "archived jobs stay where they are and are read there; the next start tries again")
			}
		}
		if store != nil {
			if _, err := store.MoveArchiveIntoMonths(w.ctx); err != nil {
				w.log.Info("conversation archive not filed by month this start", "module", "conversation", "cause", err.Error(),
					"effect", "archived chats stay where they are and are read there; the next start tries again")
			}
		}
	})
}
