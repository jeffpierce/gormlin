package credentialauthority

import (
	"context"
	"database/sql"
	"errors"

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
	read, err := a.beginRead(ctx)
	if err != nil {
		return out, err
	}
	defer read.Close()
	var sourceEnabled, refEnabled int
	err = read.QueryRow(ctx, "SELECT account_id,kind,revision,enabled FROM credential_sources WHERE source_id=?", sourceID).
		Scan(&out.Source.AccountID, &out.Source.Kind, &out.Source.Revision, &sourceEnabled)
	if err == nil {
		out.SourceExists = true
		out.Source.Enabled = sourceEnabled != 0
	} else if !errors.Is(err, sql.ErrNoRows) {
		return out, storageFailure("enrollment_source_read_failed")
	}
	var generation sql.NullInt64
	err = read.QueryRow(ctx, "SELECT account_id,source_id,revision,resolver_revision,enabled,current_generation FROM credential_references WHERE credential_reference_id=?", referenceID).
		Scan(&out.Reference.AccountID, &out.Reference.SourceID, &out.Reference.Revision, &out.Reference.ResolverRevision, &refEnabled, &generation)
	if err == nil {
		out.ReferenceExists = true
		out.Reference.Enabled = refEnabled != 0
		if generation.Valid {
			value := generation.Int64
			out.Reference.Generation = &value
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return out, storageFailure("enrollment_reference_read_failed")
	}
	if out.ReferenceExists {
		rows, err := read.Query(ctx, "SELECT route_instance_id,route_type_id,execution_mode,expected_credential_class,grant_revision FROM credential_reference_grants WHERE credential_reference_id=? ORDER BY route_instance_id,execution_mode", referenceID)
		if err != nil {
			return out, storageFailure("enrollment_grants_read_failed")
		}
		defer rows.Close()
		for rows.Next() {
			var grant EnrollmentGrantState
			if err := rows.Scan(&grant.RouteInstanceID, &grant.RouteTypeID, &grant.Mode, &grant.ExpectedCredentialClass, &grant.Revision); err != nil {
				return out, storageFailure("enrollment_grant_read_failed")
			}
			out.Grants = append(out.Grants, grant)
		}
		if rows.Err() != nil {
			return out, storageFailure("enrollment_grants_read_failed")
		}
	}
	return out, nil
}
