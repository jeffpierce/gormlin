package conversation

import (
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ChildJobKind is the jobs-home kind of a child agent's assignment.
const ChildJobKind = childJobKind

// JobDropped forgets an archived or deleted child assignment so the worker
// roster no longer lists it. Every in-process copy goes with it: the origin in
// the work registry and live control, and the child's results, publications,
// refusals and stop receipt. JobRestored brings back the assignment and its
// origin; results end with the process anyway.
func (s *Store) JobDropped(id string) {
	st, err := s.children()
	if err != nil {
		childLog(s).Error("conversation.child.drop_failed", "module", "conversation", "job_id", id, "cause", err.Error())
		return
	}
	origin := seam.OpaqueID(id)
	st.mu.Lock()
	delete(st.origins, origin)
	for rid, r := range st.results {
		if r.ChildWorkOriginID == origin {
			delete(st.results, rid)
			delete(st.published, rid)
			delete(st.quiet, rid)
		}
	}
	kept := st.refusals[:0]
	for _, r := range st.refusals {
		if r.ChildWorkOriginID != origin {
			kept = append(kept, r)
		}
	}
	st.refusals = kept
	delete(st.stops, origin)
	st.mu.Unlock()
	forgetWorkOrigin(origin)
	childLog(s).Info("conversation.child.assignment_dropped", "module", "conversation", "job_id", id)
}

// JobRestored lists an unarchived child assignment in the roster again.
func (s *Store) JobRestored(job jobfiles.Job) error {
	st, err := s.children()
	if err != nil {
		return err
	}
	var rec childOriginRecord
	if err := json.Unmarshal(job.Body, &rec); err != nil || rec.Admission.WorkOriginID == "" {
		return fmt.Errorf("child assignment %s is unreadable: %v", job.ID, err)
	}
	registerChildWorkOrigin(rec)
	st.mu.Lock()
	st.origins[rec.Admission.WorkOriginID] = rec
	st.mu.Unlock()
	recordChildWorkOrigin(rec.Admission)
	childLog(s).Info("conversation.child.assignment_restored", "module", "conversation", "job_id", job.ID)
	return nil
}
