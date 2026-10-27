package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// PreparePolicyAdmissionTx qualifies consent without consuming it. Usage calls
// FinalizePolicyAdmissionTx only after recording the actual new attempt. The
// transaction argument is unused: holds and rulings are in-process.
func (s *Store) PreparePolicyAdmissionTx(_ context.Context, _ *ledger.WriteTx, a seam.UsageAttribution, p seam.PolicyParkPreparation) (*seam.PolicyAdmissionAuthorization, error) {
	if s == nil || !s.policyParksEnabled {
		return nil, policyParkMalformed("policy_admission_owner_invalid", nil)
	}
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	return s.prepareLocked(a, p)
}

// PreviewPolicyAdmissionTx gives the usage preflight the same read-only answer.
func (s *Store) PreviewPolicyAdmissionTx(_ context.Context, _ *ledger.ReadTx, a seam.UsageAttribution, p seam.PolicyParkPreparation) (*seam.PolicyAdmissionAuthorization, error) {
	if s == nil || !s.policyParksEnabled {
		return nil, policyParkMalformed("policy_admission_preview_owner_invalid", nil)
	}
	policyHolds.mu.Lock()
	defer policyHolds.mu.Unlock()
	return s.prepareLocked(a, p)
}

// prepareLocked is the shared qualification. Caller holds policyHolds.mu.
func (s *Store) prepareLocked(a seam.UsageAttribution, p seam.PolicyParkPreparation) (*seam.PolicyAdmissionAuthorization, error) {
	if err := validatePolicyParkCheckpoint(p.Checkpoint, seam.UsageAttemptView{Attribution: a}); err != nil {
		return nil, err
	}
	if h := policyHolds.activeForOperation(a.OperationID); h != nil && h.claim != nil && s.currentEndpoint != nil && *h.claim != *s.currentEndpoint {
		return nil, catalogError(seam.CodeAttachmentStale, "policy_execution_endpoint_changed", "The pending conversation has a different current executor.")
	}
	active := policyHolds.activeForOperation(a.OperationID)
	if p.Resume == nil {
		if active != nil {
			return nil, catalogError(seam.CodeConversationBusy, "policy_resume_reference_required", "This conversation has pending work awaiting a ruling.")
		}
		return s.inheritedAuthorizationLocked(a, p)
	}
	if active == nil || active.id != p.Resume.ParkID || p.Resume.RulingCommandID == "" || p.Resume.ParkID == a.AttemptID {
		return nil, policyParkMalformed("policy_resume_source_mismatch", nil)
	}
	if active.state != "ready" || active.operation != a.OperationID {
		return nil, catalogError(seam.CodeConversationActionConflict, "policy_grant_not_ready", "The pending policy ruling is not ready to resume.")
	}
	g := policyHolds.rulings[p.Resume.RulingCommandID]
	if g == nil || g.receipt.ParkID != p.Resume.ParkID || g.receipt.OperationID != a.OperationID || g.receipt.State != "ready" ||
		g.receipt.AuthorizedAttemptID != "" || (g.command.Action != seam.PolicyParkSendOnce && g.command.Action != seam.PolicyParkRaise) {
		return nil, policyParkMalformed("policy_grant_source_mismatch", nil)
	}
	prev := active.checkpoint
	if prev.OperationID != a.OperationID || prev.PendingAttemptID != p.Resume.ParkID || prev.BoundaryDigest != p.Checkpoint.BoundaryDigest ||
		prev.Phase != p.Checkpoint.Phase || prev.WorkingRevision != p.Checkpoint.WorkingRevision {
		return nil, policyParkMalformed("policy_resume_boundary_changed", nil)
	}
	return withPolicyProvider(&seam.PolicyAdmissionAuthorization{SourceParkID: p.Resume.ParkID, RulingCommandID: p.Resume.RulingCommandID,
		Action: g.command.Action, BoundaryDigest: p.Checkpoint.BoundaryDigest, ConsumesGrant: true,
		SendOnce: g.command.Action == seam.PolicyParkSendOnce, Overrides: policyOverridesLocked(a.OperationID)}, p.Provider), nil
}

// inheritedAuthorizationLocked is persistent consent to edited rules for the
// rest of one running operation, never another one-shot grant.
func (s *Store) inheritedAuthorizationLocked(a seam.UsageAttribution, p seam.PolicyParkPreparation) (*seam.PolicyAdmissionAuthorization, error) {
	overrides := policyOverridesLocked(a.OperationID)
	if len(overrides) == 0 && p.Provider == nil {
		return nil, nil
	}
	var source seam.OpaqueID
	if p.Provider != nil {
		source = p.Provider.RulingCommandID
	} else {
		source = overrides[len(overrides)-1].RulingCommandID
	}
	g := policyHolds.rulings[source]
	if g == nil || g.receipt.OperationID != a.OperationID || g.receipt.State != "resumed" {
		return nil, policyParkMalformed("policy_inherited_source_not_dispatched", nil)
	}
	return withPolicyProvider(&seam.PolicyAdmissionAuthorization{SourceParkID: g.receipt.ParkID, RulingCommandID: source,
		Action: g.receipt.Action, BoundaryDigest: p.Checkpoint.BoundaryDigest, Overrides: overrides}, p.Provider), nil
}
