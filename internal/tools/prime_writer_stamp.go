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
// It is called at the write so the verdict reads the current grant and the
// conversation's lineage. A tool face keeps its own configured role stamp.
func WithPrimeProvenance(ctx context.Context) context.Context {
	writer, ok := seam.WriterFrom(ctx)
	if !ok || writer.Kind == seam.WriterKindToolFace || writer.Principal == "" || writer.Principal != string(ExecutionContextFrom(ctx).StandingAgentID) {
		return ctx
	}
	writer.Provenance, writer.Refusal = PrimeMutationAuthority(ctx)
	return seam.WithWriter(ctx, writer)
}
