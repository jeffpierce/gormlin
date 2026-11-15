package palace

import (
	"context"
	"errors"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// qualifyRecallItem ensures subject and evidence from recall, and the body
// and authority subsequently read by whiff, describe one pinned snapshot.
func (r *whiffRun) qualifyRecallItem(generations []seam.PalaceRecallGeneration, database string, id int64, segment int) (View, bool) {
	var expected seam.PalaceRecallGeneration
	found := false
	for _, gen := range generations {
		if gen.Database == database {
			if found {
				r.failRetrieval("duplicate_generation", database, segment)
				return nil, false
			}
			expected, found = gen, true
		}
	}
	if !found || expected.Digest == "" || database == "" || id <= 0 {
		r.failRetrieval("generation_unqualified", database, segment)
		return nil, false
	}
	view := r.viewFor(database)
	if view == nil {
		r.failRetrieval("view_unavailable", database, segment)
		return nil, false
	}
	actual := view.Generation()
	if actual.Database != database || actual.Sequence != expected.Sequence || actual.Digest != expected.Digest {
		r.log.Warn("whiff snapshot mismatch", "module", string(seam.ModulePalaceToolFace), "database", database,
			"segment", segment, "recall_generation", expected.Sequence, "recall_digest", whiffDigestPrefix(expected.Digest),
			"view_generation", actual.Sequence, "view_digest", whiffDigestPrefix(actual.Digest),
			"effect", "this database's candidates are omitted")
		r.failRetrieval("generation_mismatch", database, segment)
		return nil, false
	}
	return view, true
}

func (r *whiffRun) markWhiffDegraded(cause string) {
	if r.observation != nil {
		r.observation.Degraded = true
		if r.observation.DegradedCause == "" {
			r.observation.DegradedCause = cause
		}
	}
}

func (r *whiffRun) failRetrieval(cause, database string, segment int) {
	r.markWhiffDegraded(cause)
	r.record(WhiffDecision{Stage: whiffRetrievalStageName, Reason: WhiffReasonDegradedFailClosed, Applied: WhiffAdmissionThreshold()})
	r.log.Warn("whiff retrieval incomplete", "module", string(seam.ModulePalaceToolFace), "database", database,
		"segment", segment, "cause_type", cause, "effect", "unqualified candidates omitted")
}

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
			return "recall_" + cause
		}
	}
	return "recall_refused"
}
