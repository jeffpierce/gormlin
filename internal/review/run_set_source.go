package review

import (
	"context"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// RunReviewCatalog owns complete immutable source membership. Validation in the
// final writer reads only that retained membership and caller/run ownership;
// filesystem/Git capture happens outside the ledger writer.
type RunReviewCatalog interface {
	ResolveRunReviewSet(context.Context, seam.SurfaceEndpoint, seam.RunReviewSetRef) (seam.RunReviewSetSource, error)
	ValidateRunReviewSetTx(context.Context, *ledger.WriteTx, seam.SurfaceEndpoint, seam.RunReviewSetRef) (seam.RunReviewSetSource, error)
}

func (s *Store) SetRunReviewCatalog(catalog RunReviewCatalog) {
	if s != nil && s.runCatalog == nil {
		s.runCatalog = catalog
	}
}

func validRunSetRef(ref seam.RunReviewSetRef) bool {
	return ref.RunID != "" && ref.SnapshotID != "" && ref.SourceSetID != "" && ref.CatalogRevision > 0 && len(ref.Digest) == 64
}

func validateRunSetSource(source seam.RunReviewSetSource, endpoint seam.SurfaceEndpoint, ref seam.RunReviewSetRef) error {
	if source.Reference != ref || source.PrincipalID != endpoint.PrincipalID {
		return runSetAuthorityError("run_set_reference", "The retained review source set does not match this operator and catalog reference.")
	}
	if source.Parent.ConversationID == "" || source.Parent.StandingAgentID == "" || source.Parent.HeadID == "" || source.Parent.Generation < 0 {
		return runSetAuthorityError("run_set_parent", "The retained Jobs parent conversation coordinate is incomplete.")
	}
	if (source.Binding.ModelBindingID == "") == (source.RouteModel == nil) {
		return runSetAuthorityError("run_set_parent_selection", "The retained Jobs parent requires exactly one binding or route-model selection.")
	}
	if len(source.Repositories) == 0 {
		return runSetAuthorityError("run_set_repositories", "The complete review source set has no repository members.")
	}
	locations := map[string]bool{}
	for _, repository := range source.Repositories {
		if repository.LocationID == "" || repository.Repository == "" || locations[repository.LocationID] || len(repository.Files) == 0 {
			return errors.New("review: invalid repository source-set identity")
		}
		locations[repository.LocationID] = true
		for _, file := range repository.Files {
			if file.ArtifactID == "" || file.Path == "" || len(file.Sources) == 0 {
				return errors.New("review: explicit file source-set identity is incomplete")
			}
			for _, ref := range file.Sources {
				if ref.SourceID == "" || ref.SourceKind == "" || len(ref.Digest) != 64 {
					return errors.New("review: retained file source identity is incomplete")
				}
			}
		}
	}
	return nil
}

func runSetAuthorityError(cause, message string) error {
	return seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseValidation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationInternalDiagnostic, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/review", Type: cause}}
}

func (s *Store) revalidateRunSetTx(ctx context.Context, tx *ledger.WriteTx, endpoint seam.SurfaceEndpoint, source seam.RunReviewSetSource) error {
	current, err := s.runCatalog.ValidateRunReviewSetTx(ctx, tx, endpoint, source.Reference)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(current, source) {
		return errors.New("review: immutable run source set changed during capture")
	}
	return validateRunSetSource(current, endpoint, source.Reference)
}
