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
// roster no longer lists it. Live work-origin authority is untouched: a child
// can only be archived once it has ended.
func (s *Store) JobDropped(id string) {
	st, err := s.children()
	if err != nil {
		childLog(s).Error("conversation.child.drop_failed", "module", "conversation", "job_id", id, "cause", err.Error())
		return
	}
	st.mu.Lock()
	delete(st.origins, seam.OpaqueID(id))
	st.mu.Unlock()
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
