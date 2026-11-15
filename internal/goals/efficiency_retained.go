package goals

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// retainedEfficiencyGoal reads the unique active or archived envelope while
// excluding all goal writes and placement changes during its read.
func (s *Store) retainedEfficiencyGoal(principal, id seam.OpaqueID) (*goal, error) {
	if principal == "" || id == "" {
		return nil, fmt.Errorf("goals: exact principal and goal are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs, err := s.jobs()
	if err != nil {
		return nil, err
	}
	job, _, err := jobs.ReadRetained(string(id))
	if err != nil {
		return nil, err
	}
	if job.Kind != KindGoal {
		return nil, fmt.Errorf("goals: retained job is not a goal")
	}
	g, err := decodeGoal(job)
	if err != nil {
		return nil, err
	}
	if g.body.PrincipalID != principal {
		return nil, fmt.Errorf("goals: retained goal is unavailable for this principal")
	}
	return g, nil
}

// ReadRetainedEfficiencyGoal is an authorization-only projection; it keeps
// the ordinary active goal lists unchanged and resolves the actual successor chain.
func (s *Store) ReadRetainedEfficiencyGoal(ctx context.Context, principal, id seam.OpaqueID) (seam.GoalView, error) {
	g, err := s.retainedEfficiencyGoal(principal, id)
	if err != nil {
		return seam.GoalView{}, err
	}
	view := g.coreView()
	view.Target = s.projectGoalTarget(ctx, view.Target)
	return view, nil
}

// ReadEfficiencyCompletionEvidence checks the complete immutable identity and
// returns all retained accounting snapshots, not the bounded goal-history view.
func (s *Store) ReadEfficiencyCompletionEvidence(_ context.Context, accepted seam.GoalEfficiencyAcceptanceEvent) ([]seam.GoalAccountingSnapshot, error) {
	g, err := s.retainedEfficiencyGoal(accepted.PrincipalID, accepted.GoalID)
	if err != nil {
		return nil, err
	}
	record, ok := g.specAt(accepted.GoalRevision)
	if !ok {
		return nil, fmt.Errorf("goals: accepted revision is unavailable")
	}
	raw, err := json.Marshal(record.Spec)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(raw)
	if hex.EncodeToString(digest[:]) != accepted.SpecDigest {
		return nil, fmt.Errorf("goals: accepted specification digest differs")
	}
	matched := false
	for _, receipt := range g.body.Receipts {
		if receipt.ReceiptID == accepted.CompletionReceiptID && receipt.Action == seam.GoalComplete && receipt.Revision == accepted.GoalRevision {
			matched = true
			break
		}
	}
	if !matched {
		return nil, fmt.Errorf("goals: exact accepted completion receipt is unavailable")
	}
	// An older immutable snapshot must not be treated as current if a later
	// attribution repair discovered unallocated attempts and snapshot refresh
	// has not yet recorded that evidence.
	var latest *seam.GoalAccountingSnapshot
	for i := range g.body.Accounting {
		snapshot := &g.body.Accounting[i]
		if snapshot.CompletionReceiptID == accepted.CompletionReceiptID && snapshot.GoalRevision == accepted.GoalRevision {
			latest = snapshot
		}
	}
	if latest != nil && snapshotMissesUnallocated(g, *latest) {
		return nil, fmt.Errorf("goals: completion accounting predates unresolved attribution; refresh the accounting snapshot")
	}
	return append([]seam.GoalAccountingSnapshot{}, g.body.Accounting...), nil
}

func snapshotMissesUnallocated(g *goal, snapshot seam.GoalAccountingSnapshot) bool {
	observed := make(map[seam.OpaqueID]bool, len(snapshot.Accounting.UnallocatedAttemptIDs))
	for _, id := range snapshot.Accounting.UnallocatedAttemptIDs {
		observed[id] = true
	}
	for _, item := range g.body.Unallocated {
		if !observed[item.AttemptID] {
			return true
		}
	}
	return false
}

// EfficiencyCompletionCurrent compares a historical assessment's evidence
// with the latest retained completion snapshot, without changing either.
func (s *Store) EfficiencyCompletionCurrent(_ context.Context, principal seam.OpaqueID, completion seam.GoalEfficiencyCompletion) (bool, error) {
	g, err := s.retainedEfficiencyGoal(principal, completion.GoalID)
	if err != nil {
		return false, err
	}
	matched := false
	for _, receipt := range g.body.Receipts {
		if receipt.ReceiptID == completion.CompletionReceiptID && receipt.Revision == completion.GoalRevision && receipt.Action == seam.GoalComplete {
			matched = true
		}
	}
	if !matched {
		return false, fmt.Errorf("goals: exact completion receipt is unavailable")
	}
	var latest *seam.GoalAccountingSnapshot
	for i := range g.body.Accounting {
		snapshot := &g.body.Accounting[i]
		if snapshot.CompletionReceiptID == completion.CompletionReceiptID && snapshot.GoalRevision == completion.GoalRevision {
			latest = snapshot
		}
	}
	if latest == nil {
		return false, fmt.Errorf("goals: completion accounting is unavailable")
	}
	if snapshotMissesUnallocated(g, *latest) {
		return false, nil
	}
	for _, id := range completion.AccountingSnapshotIDs {
		if id == latest.SnapshotID {
			return true, nil
		}
	}
	return false, nil
}
