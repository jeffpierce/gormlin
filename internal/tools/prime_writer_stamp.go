package tools

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// WithPrimeProvenance puts the host's Prime-mutation verdict on the writer
// stamp for one Palace write, so the Palace role guard can tell Prime's own
// conversation from a DAG task, spawned agent or delegated goal that runs as
// agent:prime:main (gormlin_bugs:258). The stamp's Principal is only the
// standing agent the work runs as; provenance is what decides.
//
// It is called at the write, not at dispatch: the verdict can read the
// conversation's lineage from the store, and most turns never write. Only an
// in-app writer whose principal is Prime is stamped. A tool face carries its
// own configured role, and any other principal is refused by the guard on its
// own. A context with no stamp is left as it is.
func WithPrimeProvenance(ctx context.Context) context.Context {
	writer, ok := seam.WriterFrom(ctx)
	if !ok || writer.Kind == seam.WriterKindToolFace || writer.Principal != string(seam.StandingAgentID) {
		return ctx
	}
	writer.Provenance, writer.Refusal = PrimeMutationAuthority(ctx)
	return seam.WithWriter(ctx, writer)
}
