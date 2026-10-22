package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// PreparePolicyAdmissionTx qualifies consent without consuming it. Usage calls
// FinalizePolicyAdmissionTx only after inserting the actual new attempt in this
// same writer. No provider or configuration mutation occurs in either callback.
func (s *Store) PreparePolicyAdmissionTx(ctx context.Context, tx *ledger.WriteTx, a seam.UsageAttribution, p seam.PolicyParkPreparation) (*seam.PolicyAdmissionAuthorization, error) {
	if s == nil || !s.policyParksEnabled || tx == nil || !tx.BelongsTo(s.ledger) {
		return nil, policyParkMalformed("policy_admission_owner_invalid", nil)
	}
	return s.preparePolicyAdmissionQuery(ctx, tx, a, p)
}

// PreviewPolicyAdmissionTx gives the owning usage preflight the same read-only
// qualification as the writer. BeginPreparedAttempt repeats this against its
// writer snapshot before it records or consumes anything.
func (s *Store) PreviewPolicyAdmissionTx(ctx context.Context, tx *ledger.ReadTx, a seam.UsageAttribution, p seam.PolicyParkPreparation) (*seam.PolicyAdmissionAuthorization, error) {
	if s == nil || !s.policyParksEnabled || tx == nil || !tx.BelongsTo(s.ledger) {
		return nil, policyParkMalformed("policy_admission_preview_owner_invalid", nil)
	}
	return s.preparePolicyAdmissionQuery(ctx, tx, a, p)
}

func (s *Store) preparePolicyAdmissionQuery(ctx context.Context, tx policyRulingQueryer, a seam.UsageAttribution, p seam.PolicyParkPreparation) (*seam.PolicyAdmissionAuthorization, error) {
	if err := validatePolicyParkCheckpoint(p.Checkpoint, seam.UsageAttemptView{Attribution: a}); err != nil {
		return nil, err
	}
	if err := s.requireCurrentPolicyExecutorTx(ctx, tx, a.OperationID); err != nil {
		return nil, err
	}
	var activePark string
	err := tx.QueryRow(ctx, `SELECT park_id FROM conversation_policy_parks WHERE operation_id=? AND state IN `+activePolicyParkStatesSQL,
		string(a.OperationID)).Scan(&activePark)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if p.Resume == nil {
		if err == nil {
			return nil, catalogError(seam.CodeConversationBusy, "policy_resume_reference_required", "This conversation has pending work awaiting a ruling.")
		}
		return s.inheritedPolicyAuthorizationTx(ctx, tx, a, p)
	}
	if err != nil || activePark != string(p.Resume.ParkID) || p.Resume.RulingCommandID == "" || p.Resume.ParkID == a.AttemptID {
		return nil, policyParkMalformed("policy_resume_source_mismatch", err)
	}
	park, _, owner, err := readQualifiedRulingPark(ctx, tx, p.Resume.ParkID, s.currentPolicyPrincipal())
	if err != nil {
		return nil, err
	}
	if park.State != "ready" || park.OperationID != a.OperationID {
		return nil, catalogError(seam.CodeConversationActionConflict, "policy_grant_not_ready", "The pending policy ruling is not ready to resume.")
	}
	ruling, err := readPolicyRulingTx(ctx, tx, owner.PrincipalID, p.Resume.RulingCommandID)
	if err != nil {
		return nil, err
	}
	if ruling.receipt.ParkID != p.Resume.ParkID || ruling.receipt.OperationID != a.OperationID || ruling.receipt.State != "ready" ||
		ruling.receipt.AuthorizedAttemptID != "" || (ruling.command.Action != seam.PolicyParkSendOnce && ruling.command.Action != seam.PolicyParkRaise) {
		return nil, policyParkMalformed("policy_grant_source_mismatch", nil)
	}
	// The new attempt retains the original acceptance. Credential reacquisition
	// is qualified separately by the runtime; it cannot substitute another lane.
	providerAuth := withPolicyProvider(&seam.PolicyAdmissionAuthorization{SourceParkID: p.Resume.ParkID,
		RulingCommandID: p.Resume.RulingCommandID}, p.Provider)
	if _, err = qualifyPolicyParkDispatch(ctx, tx, seam.UsageAttemptView{Attribution: a, PolicyAuthorization: providerAuth}, owner.PrincipalID, s.currentEndpoint); err != nil {
		return nil, err
	}
	var raw string
	if err = tx.QueryRow(ctx, `SELECT checkpoint_json FROM conversation_policy_parks WHERE park_id=?`, activePark).Scan(&raw); err != nil {
		return nil, err
	}
	var previous seam.PolicyParkCheckpoint
	if json.Unmarshal([]byte(raw), &previous) != nil || previous.OperationID != a.OperationID || previous.PendingAttemptID != p.Resume.ParkID ||
		previous.BoundaryDigest != p.Checkpoint.BoundaryDigest || previous.Phase != p.Checkpoint.Phase || previous.WorkingRevision != p.Checkpoint.WorkingRevision {
		return nil, policyParkMalformed("policy_resume_boundary_changed", nil)
	}
	overrides, err := readPolicyOverridesTx(ctx, tx, a.OperationID)
	if err != nil {
		return nil, err
	}
	return withPolicyProvider(&seam.PolicyAdmissionAuthorization{SourceParkID: p.Resume.ParkID, RulingCommandID: p.Resume.RulingCommandID,
		Action: ruling.command.Action, BoundaryDigest: p.Checkpoint.BoundaryDigest, ConsumesGrant: true,
		SendOnce: ruling.command.Action == seam.PolicyParkSendOnce, Overrides: overrides}, p.Provider), nil
}

func (s *Store) currentPolicyPrincipal() seam.OpaqueID {
	if s.currentEndpoint == nil {
		return ""
	}
	return s.currentEndpoint.PrincipalID
}

func (s *Store) inheritedPolicyAuthorizationTx(ctx context.Context, tx policyRulingQueryer, a seam.UsageAttribution, p seam.PolicyParkPreparation) (*seam.PolicyAdmissionAuthorization, error) {
	overrides, err := readPolicyOverridesTx(ctx, tx, a.OperationID)
	if err != nil || (len(overrides) == 0 && p.Provider == nil) {
		return nil, err
	}
	// All entries were qualified against this operation and their real settings
	// receipts. This is persistent consent to edited rules, never another one-shot.
	var source seam.OpaqueID
	if p.Provider != nil {
		source = p.Provider.RulingCommandID
	} else {
		source = overrides[len(overrides)-1].RulingCommandID
	}
	ruling, err := readPolicyRulingTx(ctx, tx, s.currentPolicyPrincipal(), source)
	if err != nil {
		return nil, err
	}
	if ruling.receipt.OperationID != a.OperationID || ruling.receipt.State != "resumed" {
		return nil, policyParkMalformed("policy_inherited_source_not_dispatched", nil)
	}
	auth := withPolicyProvider(&seam.PolicyAdmissionAuthorization{SourceParkID: ruling.receipt.ParkID, RulingCommandID: source,
		Action: ruling.receipt.Action, BoundaryDigest: p.Checkpoint.BoundaryDigest, Overrides: overrides}, p.Provider)
	if _, err = qualifyPolicyParkDispatch(ctx, tx, seam.UsageAttemptView{Attribution: a, PolicyAuthorization: auth}, s.currentPolicyPrincipal(), s.currentEndpoint); err != nil {
		return nil, err
	}
	return auth, nil
}
