package credentialauthority

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// EnrollmentState exposes existence and identity only. Private locators remain
// inside the credential authority, including when an existing locator is bad.
type EnrollmentState struct {
	SourceExists    bool
	ReferenceExists bool
	Source          EnrollmentSourceState
	Reference       EnrollmentReferenceState
	Grants          []EnrollmentGrantState
}

type EnrollmentGrantState struct {
	seam.CredentialGrant
	Revision int64
}

type EnrollmentSourceState struct {
	AccountID string
	Kind      string
	Revision  int64
	Enabled   bool
}

type EnrollmentReferenceState struct {
	AccountID        string
	SourceID         string
	Revision         int64
	ResolverRevision int64
	Enabled          bool
	Generation       *int64
}

func (a *Authority) ReadEnrollmentState(ctx context.Context, sourceID, referenceID string) (EnrollmentState, error) {
	var out EnrollmentState
	if a == nil || sourceID == "" || referenceID == "" {
		return out, validationFailure("enrollment_identity_missing")
	}
	if err := a.open(); err != nil {
		return out, err
	}
	if source, err := a.state.source(sourceID); err == nil {
		out.SourceExists = true
		out.Source = EnrollmentSourceState{AccountID: source.AccountID, Kind: source.Kind, Revision: source.Revision, Enabled: source.Enabled}
	}
	if ref, err := a.state.reference(referenceID); err == nil {
		out.ReferenceExists = true
		out.Reference = EnrollmentReferenceState{AccountID: ref.AccountID, SourceID: ref.SourceID, Revision: ref.Revision, ResolverRevision: ref.ResolverRevision, Enabled: ref.Enabled, Generation: ref.Generation}
		for _, g := range a.state.grantsOf(referenceID) {
			out.Grants = append(out.Grants, EnrollmentGrantState{CredentialGrant: g.Grant, Revision: g.Revision})
		}
	}
	return out, nil
}
