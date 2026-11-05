package conversation

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"sync"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// childJobKind is the jobfiles kind of a child's assignment. The envelope's
// Body is a childOriginRecord; everything else about a child lives in this
// process.
const childJobKind = "child"

// childOriginRecord is one admitted child: its admission and the command that
// asked for it (kept in canonical form so the hidden endpoint survives).
type childOriginRecord struct {
	Admission seam.ChildAdmission   `json:"admission"`
	Command   canonicalChildCommand `json:"command"`
	// Delivery is the parent result selection the work executor enrolled the
	// child with; a child that ends with the host is delivered with it.
	Delivery *seam.WorkExecutionEnroll `json:"delivery,omitempty"`
	// Results and Publications are the child's captured results and their
	// parent publications, kept in the job file; children() refills the
	// in-process books from them.
	Results      []seam.ChildResultObservation `json:"results,omitempty"`
	Publications []seam.ChildResultPublication `json:"publications,omitempty"`
	// Quiet are the results recorded without waking the parent.
	Quiet []childQuietResult `json:"quiet,omitempty"`
}

// childState is a Store's in-process child bookkeeping. The assignment, its
// captured results and their publications are written to jobs/<origin>.json
// and rebuilt from it at boot; refusals and stops end with the process.
type childState struct {
	mu        sync.Mutex
	loaded    bool
	origins   map[seam.OpaqueID]childOriginRecord
	results   map[seam.OpaqueID]seam.ChildResultObservation
	resultSeq int64
	published map[seam.OpaqueID]seam.ChildResultPublication
	quiet     map[seam.OpaqueID]childQuietResult
	refusals  []seam.ChildResultCaptureRefusal
	stops     map[seam.OpaqueID]seam.ChildStopReceipt
}

var childStates = struct {
	mu      sync.Mutex
	byStore map[*Store]*childState
}{byStore: map[*Store]*childState{}}

func childLog(s *Store) *slog.Logger {
	if s != nil && s.log != nil {
		return s.log
	}
	return slog.Default()
}

// children returns the store's child state, reading its assignment jobs on
// first use. A job file that cannot be read is an error at the point of cause.
func (s *Store) children() (*childState, error) {
	if s == nil || s.homes == nil {
		return nil, admissionProtocol("child_state_unavailable", "The child assignment store is not available.")
	}
	childStates.mu.Lock()
	st := childStates.byStore[s]
	if st == nil {
		st = &childState{origins: map[seam.OpaqueID]childOriginRecord{}, results: map[seam.OpaqueID]seam.ChildResultObservation{},
			published: map[seam.OpaqueID]seam.ChildResultPublication{}, quiet: map[seam.OpaqueID]childQuietResult{},
			stops: map[seam.OpaqueID]seam.ChildStopReceipt{}}
		childStates.byStore[s] = st
	}
	childStates.mu.Unlock()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.loaded {
		return st, nil
	}
	jobs, err := s.homes.Jobs.List(childJobKind)
	if err != nil {
		return nil, fmt.Errorf("conversation: reading child assignment jobs: %w", err)
	}
	nResults, nPublications, nQuiet := 0, 0, 0
	for _, job := range jobs {
		var rec childOriginRecord
		if err := json.Unmarshal(job.Body, &rec); err != nil || rec.Admission.WorkOriginID == "" {
			childLog(s).Error("conversation.child.job_unreadable", "module", "conversation", "job_id", job.ID, "state", job.State)
			continue
		}
		results, publications := st.adoptChildRecords(&rec)
		nResults += results
		nPublications += publications
		nQuiet += st.adoptQuietRecords(&rec)
		registerChildWorkOrigin(rec)
		st.origins[rec.Admission.WorkOriginID] = rec
		recordChildWorkOrigin(rec.Admission)
	}
	st.loaded = true
	childLog(s).Info("conversation.child.assignments_loaded", "module", "conversation", "children", len(st.origins),
		"results_rebuilt", nResults, "publications_rebuilt", nPublications, "quiet_rebuilt", nQuiet)
	return st, nil
}

// LoadChildOrigins reads the child assignment jobs at boot so lookups that
// cannot reach a Store (childConversation, spawnedChildConversationIDs)
// already know the children of earlier runs.
func (s *Store) LoadChildOrigins() error {
	_, err := s.children()
	return err
}

// childOrigin returns the admitted child with this origin id.
func (s *Store) childOrigin(id seam.OpaqueID) (childOriginRecord, bool, error) {
	st, err := s.children()
	if err != nil {
		return childOriginRecord{}, false, err
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	rec, ok := st.origins[id]
	return rec, ok, nil
}

// childOriginByOperation finds a child by its admission operation id.
func (s *Store) childOriginByOperation(op seam.OpaqueID) (childOriginRecord, bool, error) {
	st, err := s.children()
	if err != nil {
		return childOriginRecord{}, false, err
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, rec := range st.origins {
		if rec.Admission.OperationID == op {
			return rec, true, nil
		}
	}
	return childOriginRecord{}, false, nil
}

// childOriginList returns the admitted children ordered by creation.
func (s *Store) childOriginList() ([]childOriginRecord, error) {
	st, err := s.children()
	if err != nil {
		return nil, err
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	return sortedChildOrigins(st), nil
}

func sortedChildOrigins(st *childState) []childOriginRecord {
	out := make([]childOriginRecord, 0, len(st.origins))
	for _, rec := range st.origins {
		out = append(out, rec)
	}
	sort.Slice(out, func(a, b int) bool {
		x, y := out[a].Admission, out[b].Admission
		if !x.CreatedAt.Equal(y.CreatedAt) {
			return x.CreatedAt.Before(y.CreatedAt)
		}
		return x.WorkOriginID < y.WorkOriginID
	})
	return out
}

// allLoadedChildOrigins serves lookups that have no Store in reach.
func allLoadedChildOrigins() []childOriginRecord {
	childStates.mu.Lock()
	states := make([]*childState, 0, len(childStates.byStore))
	for _, st := range childStates.byStore {
		states = append(states, st)
	}
	childStates.mu.Unlock()
	var out []childOriginRecord
	for _, st := range states {
		st.mu.Lock()
		out = append(out, sortedChildOrigins(st)...)
		st.mu.Unlock()
	}
	return out
}

// saveChildOrigin records an admitted child in the process and writes its
// assignment job.
func (s *Store) saveChildOrigin(rec childOriginRecord) error {
	st, err := s.children()
	if err != nil {
		return err
	}
	body, err := json.Marshal(rec)
	if err != nil {
		return admissionProtocol("child_job_encoding", "The child assignment could not be encoded.")
	}
	adm := rec.Admission
	job := jobfiles.Job{ID: string(adm.WorkOriginID), Kind: childJobKind, Title: rec.Command.Title, State: jobfiles.StateRunning,
		Owner:     jobfiles.Owner{ConversationID: string(adm.Source.ConversationID), StandingAgentID: string(adm.Child.StandingAgentID)},
		CreatedAt: adm.CreatedAt, Body: body}
	if err := s.homes.Jobs.Write(job); err != nil {
		return fmt.Errorf("conversation: writing child assignment job %s: %w", job.ID, err)
	}
	registerChildWorkOrigin(rec)
	st.mu.Lock()
	st.origins[adm.WorkOriginID] = rec
	st.mu.Unlock()
	recordChildWorkOrigin(adm)
	return nil
}

// recordChildWorkOrigin gives live controls the producer authority of an
// admitted child (DAG workers are children of a dag.run producer).
func recordChildWorkOrigin(adm seam.ChildAdmission) {
	RecordWorkOrigin(adm.WorkOriginID, string(adm.Producer.Kind), "child", string(adm.OperationID), adm.Producer)
}

// settleChildJob moves a child's assignment job to its final state. The job
// stays readable after the child ends.
func (s *Store) settleChildJob(origin seam.OpaqueID, state, cause string) {
	childJobMu.Lock()
	defer childJobMu.Unlock()
	jobs := s.homes.Jobs
	job, err := jobs.Read(string(origin))
	if err != nil {
		childLog(s).Error("conversation.child.job_settle_failed", "module", "conversation", "job_id", origin, "state", state, "cause", err.Error())
		return
	}
	if cause != "" || job.State != state {
		job.Cause = cause
	}
	job.State = state
	if err := jobs.Write(job); err != nil {
		childLog(s).Error("conversation.child.job_settle_failed", "module", "conversation", "job_id", origin, "state", state, "cause", err.Error())
		return
	}
	childLog(s).Info("conversation.child.job_settled", "module", "conversation", "job_id", origin, "state", state)
}

func jobStateForOutcome(o seam.Outcome) string {
	switch o {
	case seam.OutcomeCompleted:
		return jobfiles.StateDone
	case seam.OutcomeCancelled:
		return jobfiles.StateCancelled
	case seam.OutcomeHeld:
		return jobfiles.StateHeld
	case seam.OutcomeInterrupted:
		return jobfiles.StateInterrupted
	default:
		return jobfiles.StateFailed
	}
}
