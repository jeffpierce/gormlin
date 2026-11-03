package goals

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// KindGoal is the jobs-home kind of a goal file: jobs/<goal id>.json.
const KindGoal = "goal"

// goalBody is the whole of one goal's durable state: its plan (the
// specification revisions), progress and history. It is the Body of the goal's
// job file. Every list only grows, and a record's position in its list is its
// stable place in history paging.
type goalBody struct {
	PrincipalID     seam.OpaqueID               `json:"principal_id"`
	StandingAgentID seam.OpaqueID               `json:"standing_agent_id"`
	Original        seam.ConversationCoordinate `json:"original_target"`
	Spec            seam.GoalSpec               `json:"spec"`
	State           seam.GoalState              `json:"state"`
	Blocker         *seam.GoalBlocker           `json:"blocker,omitempty"`

	Specs         []specRecord                       `json:"specs"`
	Receipts      []seam.GoalReceipt                 `json:"receipts"`
	Progress      []progressRecord                   `json:"progress"`
	Decisions     []seam.GoalContinuationDecision    `json:"decisions"`
	Recovery      []recoveryRecord                   `json:"recovery,omitempty"`
	Budgets       []seam.GoalBudgetObservation       `json:"budgets,omitempty"`
	Memberships   []membershipRecord                 `json:"memberships,omitempty"`
	Unallocated   []unallocatedRecord                `json:"unallocated,omitempty"`
	Children      []childRecord                      `json:"children,omitempty"`
	Cancellations []seam.GoalCancellationObservation `json:"cancellations,omitempty"`
	Accounting    []seam.GoalAccountingSnapshot      `json:"accounting,omitempty"`
	Repairs       []seam.GoalUsageAttributionRepair  `json:"repairs,omitempty"`
	// Acceptances are the operator's efficiency acceptance events for this goal.
	Acceptances []seam.GoalEfficiencyAcceptanceEvent `json:"efficiency_acceptances,omitempty"`
	// Assessments are the efficiency assessments computed for this goal, kept
	// as produced so a later history read returns the same id, time and numbers.
	Assessments []seam.GoalEfficiencyAssessment `json:"efficiency_assessments,omitempty"`
}

type specRecord struct {
	Revision  uint64         `json:"revision"`
	State     seam.GoalState `json:"state"`
	CreatedAt time.Time      `json:"created_at"`
	Spec      seam.GoalSpec  `json:"spec"`
}

type progressRecord struct {
	Revision uint64            `json:"revision"`
	Progress seam.GoalProgress `json:"progress"`
}

type recoveryRecord struct {
	DecisionID  seam.OpaqueID                            `json:"decision_id"`
	Observation seam.GoalContinuationRecoveryObservation `json:"observation"`
}

type membershipRecord struct {
	AttemptID    seam.OpaqueID `json:"attempt_id"`
	GoalRevision uint64        `json:"goal_revision"`
	WorkRole     string        `json:"work_role"`
	LinkedAt     time.Time     `json:"linked_at"`
}

type unallocatedRecord struct {
	AttemptID  seam.OpaqueID `json:"attempt_id"`
	Reason     string        `json:"reason"`
	ObservedAt time.Time     `json:"observed_at"`
}

type childRecord struct {
	WorkOriginID      seam.OpaqueID `json:"work_origin_id"`
	GoalRevision      uint64        `json:"goal_revision"`
	ParentOperationID seam.OpaqueID `json:"parent_operation_id,omitempty"`
	State             string        `json:"state"`
	LinkedAt          time.Time     `json:"linked_at"`
	ObservedAt        time.Time     `json:"observed_at,omitempty"`
	// Kind is empty for delegated conversation work and childKindJob for a
	// background command job, whose work origin is its job id.
	Kind         string        `json:"kind,omitempty"`
	JobAttemptID seam.OpaqueID `json:"job_attempt_id,omitempty"`
}

// goal is one loaded goal file.
type goal struct {
	job  jobfiles.Job
	body goalBody
}

func (g *goal) id() seam.OpaqueID { return seam.OpaqueID(g.job.ID) }

// revision is the number of specification revisions: the goal's current
// revision is simply how many times its plan or state has been committed.
func (g *goal) revision() uint64 { return uint64(len(g.body.Specs)) }

// commitRevision appends the current spec and state as the next revision.
func (g *goal) commitRevision(at time.Time) uint64 {
	rev := g.revision() + 1
	g.body.Specs = append(g.body.Specs, specRecord{Revision: rev, State: g.body.State, CreatedAt: at, Spec: g.body.Spec})
	return rev
}

func (g *goal) specAt(revision uint64) (specRecord, bool) {
	if revision == 0 || revision > g.revision() {
		return specRecord{}, false
	}
	return g.body.Specs[revision-1], true
}

func decodeGoal(job jobfiles.Job) (*goal, error) {
	g := &goal{job: job}
	if err := json.Unmarshal(job.Body, &g.body); err != nil {
		return nil, fmt.Errorf("goals: goal file %s has an unreadable body: %w", job.ID, err)
	}
	readInterrupted(g)
	return g, nil
}

// InterruptedBlockerKind names the blocker of an active goal whose process
// ended: boot marked its job file interrupted (jobfiles.MarkInterrupted).
const InterruptedBlockerKind = "interrupted"

// readInterrupted reports an active goal from an earlier run honestly. Its
// job file says interrupted because no worker survived the restart, so the
// goal reads as blocked with that cause until the operator resumes it; it is
// never shown as active work that nothing is doing. A paused, blocked or
// exhausted goal needed no worker and keeps its own state.
func readInterrupted(g *goal) {
	if g.job.State != jobfiles.StateInterrupted || g.body.State != seam.GoalActive {
		return
	}
	cause := strings.TrimSpace(g.job.Cause)
	if cause == "" {
		cause = "Gormlin stopped while this goal was active."
	}
	g.body.State = seam.GoalBlocked
	g.body.Blocker = &seam.GoalBlocker{Kind: InterruptedBlockerKind, Cause: cause}
}

// jobState maps a goal state onto the shared job envelope states. The body's
// own State stays authoritative for goals; the envelope is for listing.
func jobState(state seam.GoalState) string {
	switch state {
	case seam.GoalActive:
		return jobfiles.StateRunning
	case seam.GoalCompleted:
		return jobfiles.StateDone
	case seam.GoalStopped:
		return jobfiles.StateCancelled
	default:
		return jobfiles.StateHeld
	}
}

func goalTitle(objective string) string {
	title := strings.Join(strings.Fields(objective), " ")
	if r := []rune(title); len(r) > 80 {
		title = string(r[:80])
	}
	return title
}

func (g *goal) encode() (jobfiles.Job, error) {
	raw, err := json.Marshal(g.body)
	if err != nil {
		return jobfiles.Job{}, err
	}
	job := g.job
	job.Kind, job.Title, job.State, job.Body = KindGoal, goalTitle(g.body.Spec.Objective), jobState(g.body.State), raw
	job.Cause = ""
	if g.body.Blocker != nil {
		job.Cause = g.body.Blocker.Kind
	}
	job.Owner = jobfiles.Owner{ConversationID: string(g.body.Original.ConversationID), StandingAgentID: string(g.body.StandingAgentID)}
	return job, nil
}
