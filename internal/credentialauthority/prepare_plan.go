package credentialauthority

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ResolveTarget identifies the exact account, source, reference, route, and
// revision fence observed by a preparation.
type ResolveTarget struct {
	ReferenceID               string
	SourceID                  string
	AccountID                 string
	RouteInstanceID           string
	RouteTypeID               string
	Mode                      seam.ExecutionMode
	ExpectedCredentialClass   string
	ExpectedSourceRevision    int64
	ExpectedReferenceRevision int64
	ExpectedGrantRevision     int64
	ExpectedGeneration        *int64
	HistoricalGeneration      *int64
}

// ActivationPlan composes read-only credential observation with optional
// source/reference mutations for one outer configuration transaction.
type ActivationPlan struct {
	ConfigRevision seam.ConfigRevision
	Enroll         *EnrollSourceRequest
	Replace        *ReplaceSourceRequest
	Register       *RegisterReferenceRequest
	Target         ResolveTarget
	// RequalifyCurrent is an explicit same-source generation transition. It
	// preserves the source/reference/grant/pin identity while observing fresh
	// current material; ordinary activation and historical recovery never infer
	// this mode.
	RequalifyCurrent bool `json:",omitempty"`
	forceNewSubject  bool
}

// PreparedBindingView is a read-only provisional runtime binding view. It is
// usable only while the owning coordinator keeps its candidate inactive.
type PreparedBindingView struct {
	CredentialReference  seam.CredentialReferenceID
	CredentialGeneration int64
	ExpectedAuthClass    seam.AuthClass
	Credential           seam.CredentialHandle
	CredentialExpiresAt  *time.Time
	PinID                string
	PinRevision          int64
}

type preparedState uint8

const (
	preparedOpen preparedState = iota + 1
	preparedApplied
	preparedCommitted
	preparedDiscarded
	preparedUnknown
)

type preparationFailure struct {
	err     error
	outcome string
	holdID  string
}

func (e *preparationFailure) Error() string { return e.err.Error() }
func (e *preparationFailure) Unwrap() error { return e.err }

type preparedCredential struct {
	mu                    sync.Mutex
	authority             *Authority
	plan                  ActivationPlan
	sourceBefore          SourceRecord
	sourceAfter           SourceRecord
	sourceBeforeExists    bool
	referenceBefore       storedReference
	referenceAfter        storedReference
	referenceBeforeExists bool
	grantBefore           storedGrant
	grantAfter            storedGrant
	grantBeforeExists     bool
	selected              *generationRow
	observed              ObservedCredential
	bindingHandle         seam.CredentialHandle
	qualification         CredentialQualification
	fingerprint           string
	keyID                 string
	generation            int64
	resolverRevision      int64
	insertGeneration      bool
	receipt               Receipt
	state                 preparedState
	subjectQualified      bool
	subjectApplied        bool
	subjectBatch          *PreparedActivationBatch
	pinID                 string
	pinRevision           int64
	subjectMode           SubjectPinMode
	subjectPinBefore      storedSubjectPin
	subjectPinBeforeFound bool
	subjectPinBeforeRead  bool
}

func (p *preparedCredential) failState() error {
	if p == nil {
		return validationFailure("prepared_missing")
	}
	switch p.state {
	case preparedDiscarded:
		return unavailableFailure("prepared_discarded")
	case preparedUnknown:
		return conflictFailure("prepared_commit_unknown")
	case preparedCommitted:
		return conflictFailure("prepared_already_committed")
	case preparedApplied:
		return conflictFailure("prepared_already_applied")
	}
	return nil
}

// PreparedCredential is the opaque observation used by the activation join.
// Its BindingView is provisional until the caller's outer transaction commits.
type PreparedCredential = preparedCredential

func (p *preparedCredential) BindingView() (PreparedBindingView, error) {
	if p == nil {
		return PreparedBindingView{}, validationFailure("prepared_missing")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state == preparedDiscarded || p.state == preparedUnknown {
		return PreparedBindingView{}, p.failState()
	}
	if !p.subjectQualified {
		return PreparedBindingView{}, subjectHold("subject group is not qualified")
	}
	if p.generation <= 0 || p.bindingHandle == nil {
		return PreparedBindingView{}, validationFailure("prepared_handle_missing")
	}
	var expires *time.Time
	if p.observed.ExpiresAt != nil {
		value := *p.observed.ExpiresAt
		expires = &value
	}
	return PreparedBindingView{
		CredentialReference:  seam.CredentialReferenceID(p.plan.Target.ReferenceID),
		CredentialGeneration: p.generation,
		ExpectedAuthClass:    p.qualification.ExpectedAuthClass,
		Credential:           p.bindingHandle,
		CredentialExpiresAt:  expires,
		PinID:                p.pinID, PinRevision: p.pinRevision,
	}, nil
}

// Discard releases a provisional preparation after outer rollback or when the
// coordinator abandons it. A copied binding remains usable until its consumer
// aborts the inactive runtime candidate.
func (p *preparedCredential) Discard() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state == preparedCommitted || p.state == preparedDiscarded {
		return
	}
	wipeFingerprintInput(p.observed.PrivateFingerprintInput)
	p.observed.PrivateFingerprintInput = nil
	p.observed.Handle = nil
	p.bindingHandle = nil
	p.state = preparedDiscarded
}

func cloneActivationPlan(plan ActivationPlan) ActivationPlan {
	copyPlan := plan
	if plan.Enroll != nil {
		value := *plan.Enroll
		copyPlan.Enroll = &value
	}
	if plan.Replace != nil {
		value := *plan.Replace
		copyPlan.Replace = &value
	}
	if plan.Register != nil {
		value := *plan.Register
		value.Grants = append([]Grant(nil), plan.Register.Grants...)
		copyPlan.Register = &value
	}
	if plan.Target.ExpectedGeneration != nil {
		value := *plan.Target.ExpectedGeneration
		copyPlan.Target.ExpectedGeneration = &value
	}
	if plan.Target.HistoricalGeneration != nil {
		value := *plan.Target.HistoricalGeneration
		copyPlan.Target.HistoricalGeneration = &value
	}
	return copyPlan
}

func (a *Authority) validateActivationPlan(plan ActivationPlan) error {
	if plan.ConfigRevision.IsZero() || len(plan.ConfigRevision.String()) > maxText {
		return validationFailure("config_revision_missing")
	}
	if plan.Enroll != nil && plan.Replace != nil {
		return conflictFailure("multiple_source_mutations")
	}
	target := plan.Target
	if !bounded(target.ReferenceID, maxText) || !bounded(target.AccountID, maxText) ||
		!bounded(target.RouteInstanceID, maxText) || !bounded(target.RouteTypeID, maxText) ||
		!bounded(target.ExpectedCredentialClass, maxText) || !target.Mode.Valid() {
		return validationFailure("activation_coordinates")
	}
	if target.ExpectedSourceRevision < 0 || target.ExpectedReferenceRevision < 0 || target.ExpectedGrantRevision < 0 {
		return validationFailure("activation_expected_revision")
	}
	if plan.Enroll != nil {
		if plan.Enroll.ConfigRevision.String() != plan.ConfigRevision.String() ||
			plan.Enroll.ExpectedSourceRevision != 0 ||
			plan.Enroll.SourceID != target.SourceID ||
			plan.Enroll.AccountID != target.AccountID {
			return conflictFailure("enroll_plan_identity")
		}
	}
	if plan.Replace != nil {
		if plan.Replace.ConfigRevision.String() != plan.ConfigRevision.String() ||
			plan.Replace.SourceID != target.SourceID ||
			plan.Replace.AccountID != "" && plan.Replace.AccountID != target.AccountID ||
			plan.Replace.ExpectedSourceRevision != target.ExpectedSourceRevision {
			return conflictFailure("replace_plan_identity")
		}
	}
	if plan.Register != nil {
		if plan.Register.ConfigRevision.String() != plan.ConfigRevision.String() ||
			plan.Register.ReferenceID != target.ReferenceID ||
			plan.Register.AccountID != target.AccountID ||
			plan.Register.SourceID != target.SourceID ||
			plan.Register.ExpectedReferenceRevision != target.ExpectedReferenceRevision {
			return conflictFailure("register_plan_identity")
		}
	}
	if plan.Enroll == nil && plan.Replace == nil && target.ExpectedSourceRevision <= 0 {
		return validationFailure("source_revision_missing")
	}
	if plan.Register == nil && target.ExpectedReferenceRevision <= 0 {
		return validationFailure("reference_revision_missing")
	}
	if target.ExpectedGeneration != nil && *target.ExpectedGeneration <= 0 {
		return validationFailure("generation_invalid")
	}
	if target.HistoricalGeneration != nil && *target.HistoricalGeneration <= 0 {
		return validationFailure("historical_generation_invalid")
	}
	if err := validateRequalificationPlan(plan); err != nil {
		return err
	}
	return nil
}

func (a *Authority) validationFailureReceipt(ctx context.Context, request ResolveRequest, failure error) error {
	var prepared *preparationFailure
	outcome, holdID, original := "invalid", "", failure
	if errors.As(failure, &prepared) {
		outcome, holdID, original = prepared.outcome, prepared.holdID, prepared.err
	}
	if request.ConfigRevision.IsZero() || !bounded(request.ReferenceID, maxText) || len(request.ConfigRevision.String()) > maxText {
		return original
	}
	receipt := a.receipt("resolve", "", request.ConfigRevision, a.clock())
	receipt.ReferenceID, receipt.AccountID, receipt.Outcome, receipt.HoldID = request.ReferenceID, request.AccountID, outcome, holdID
	if err := a.recordResolution(ctx, receipt); err != nil {
		return storageFailure("resolution_receipt_commit")
	}
	return original
}

func prepareFailure(err error, outcome, holdID string) error {
	return &preparationFailure{err: err, outcome: outcome, holdID: holdID}
}

func prepareUnavailable(kind string) error {
	return prepareFailure(unavailableFailure(kind), "unavailable", "")
}

// prepareHold names the hold's typed cause at the decision point, because the
// hold ID is reused across unrelated preparation failures and only some of them
// may offer an explicit same-source repair (see the HoldCause block in
// errors.go). The description is the operator-facing Message and the fixed
// remediation is the Action, matching holdError's parameter order at the other
// call sites; the two arguments used to be passed transposed here.
func prepareHold(id, cause, message string) error {
	return prepareFailure(holdErrorWithCause(id, cause,
		"qualify the selected credential through its owning authority before retrying", message), "held", id)
}
