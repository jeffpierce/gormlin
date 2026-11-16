package palace

// whiff_pipeline_qualification.go — Gormlin-native. What a whiff run keeps
// from a recall page, and how it counts what it could not keep.
//
// A candidate's subject, rank and arm evidence come from the recall page; its
// body and authority claims come from the run's own View. The failure to
// prevent is a candidate ranked and titled from one revision of a memory but
// shown with another revision's text, or with no text because the View does
// not hold that memory. Production recall ranks over the run's own Views
// (recall_pinned.go), so both halves read one Generation and cannot differ. A
// recall service that acquires its own View per call can read a newer or older
// Generation than the run's; then each candidate is checked on its own
// revision, its UpdatedAt (every save moves it, an embedding commit does not),
// and only a candidate whose revision differs, or that the View lacks, is left
// out. A write anywhere else in the database costs no other candidate.

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// qualifyRecallItem returns the run View's copy of one page item when it is the
// same revision the page ranked.
func (r *whiffRun) qualifyRecallItem(item seam.PalaceRecallItem, segment int) (Memory, bool) {
	database, id := item.Database, item.Memory.ID
	if database == "" || id <= 0 {
		r.failRetrieval("recall_item_unqualified", database, segment)
		return Memory{}, false
	}
	view := r.viewFor(database)
	if view == nil {
		r.failRetrieval("view_unavailable", database, segment)
		return Memory{}, false
	}
	memory, ok := view.Memory(id)
	if !ok || memory.UpdatedAt.UTC().Format(time.RFC3339Nano) != item.Memory.UpdatedAt {
		// A memory saved after one side read it. Not lost context: the next
		// message reads the newer revision.
		r.report.changed++
		r.log.Debug("whiff candidate changed since recall", "module", string(seam.ModulePalaceToolFace),
			"database", database, "segment", segment, "in_view", ok, "effect", "this candidate is left out")
		return Memory{}, false
	}
	return memory, true
}

func (r *whiffRun) markWhiffDegraded(cause string) {
	if r.observation != nil {
		r.observation.Degraded = true
		if r.observation.DegradedCause == "" {
			r.observation.DegradedCause = cause
		}
	}
}

// failRetrieval records one occurrence of a cause that lost context. The
// decision and the DEBUG line are per occurrence; the WARN is the run's one
// line for the cause, written when the run ends (whiff_pipeline_budget.go).
func (r *whiffRun) failRetrieval(cause, database string, segment int) {
	r.markWhiffDegraded(cause)
	r.record(WhiffDecision{Stage: whiffRetrievalStageName, Reason: WhiffReasonDegradedFailClosed, Applied: WhiffAdmissionThreshold()})
	r.report.fail(cause, database, segment)
	r.log.Debug("whiff retrieval incomplete", "module", string(seam.ModulePalaceToolFace), "database", database,
		"segment", segment, "cause_type", cause, "effect", "unqualified candidates omitted")
}

// whiffRetrievalCause names a refused retrieval by its typed cause, prefixed
// "recall_" once: recall's own causes already carry the prefix.
func whiffRetrievalCause(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "recall_cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "recall_deadline_exceeded"
	}
	var typed seam.TypedError
	if errors.As(err, &typed) {
		cause := typed.UnderlyingCause.Type
		if len(cause) > 0 && len(cause) <= 80 && strings.Trim(cause, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") == "" {
			if strings.HasPrefix(cause, "recall_") {
				return cause
			}
			return "recall_" + cause
		}
	}
	return "recall_refused"
}
