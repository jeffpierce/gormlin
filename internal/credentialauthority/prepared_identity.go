package credentialauthority

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// PreparedCredentialIdentity is the non-secret identity observed for a
// prepared credential. It is a copied view; it contains no handle, token,
// fingerprint, or source-file material.
type PreparedCredentialIdentity struct {
	ConfigRevision    seam.ConfigRevision
	Target            ResolveTarget
	SourceRevision    int64
	ReferenceRevision int64
	GrantRevision     int64
	ResolverRevision  int64
	Generation        int64
	AuthClass         seam.AuthClass
	ExpiresAt         *time.Time
	PinID             string
	PinRevision       int64
}

// Identity returns the authority-owned observation needed by a coordinator to
// compare a candidate binding with its prepared credential. The returned
// target pointers and expiry are independent copies.
func (p *preparedCredential) Identity() (PreparedCredentialIdentity, error) {
	if p == nil {
		return PreparedCredentialIdentity{}, validationFailure("prepared_missing")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.subjectQualified {
		return PreparedCredentialIdentity{}, subjectHold("subject group is not qualified")
	}
	if p.state == preparedDiscarded || p.state == preparedUnknown {
		return PreparedCredentialIdentity{}, p.failState()
	}
	target := cloneResolveTarget(p.plan.Target)
	var expires *time.Time
	if p.observed.ExpiresAt != nil {
		value := *p.observed.ExpiresAt
		expires = &value
	}
	return PreparedCredentialIdentity{
		ConfigRevision:    p.plan.ConfigRevision,
		Target:            target,
		SourceRevision:    p.sourceAfter.Revision,
		ReferenceRevision: p.referenceAfter.Revision,
		GrantRevision:     p.grantAfter.Revision,
		ResolverRevision:  p.resolverRevision,
		Generation:        p.generation,
		AuthClass:         p.qualification.ExpectedAuthClass,
		ExpiresAt:         expires,
		PinID:             p.pinID, PinRevision: p.pinRevision,
	}, nil
}

func cloneResolveTarget(target ResolveTarget) ResolveTarget {
	copyTarget := target
	if target.ExpectedGeneration != nil {
		value := *target.ExpectedGeneration
		copyTarget.ExpectedGeneration = &value
	}
	if target.HistoricalGeneration != nil {
		value := *target.HistoricalGeneration
		copyTarget.HistoricalGeneration = &value
	}
	return copyTarget
}
