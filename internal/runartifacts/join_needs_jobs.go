package runartifacts

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// errRunSourcesMissing names what composition has not connected yet: the DAG
// run job, its review proposals/actions and its log exports now live with
// their own owners, and runartifacts reads them through RunSources.
var errRunSourcesMissing = errors.New("run artifacts: RunSources not connected (join needs: Store.SetRunSources from the dag and review owners)")

type unavailableSources struct{}

func (unavailableSources) ReadRun(context.Context, seam.OpaqueID) (RunInfo, error) {
	return RunInfo{}, errRunSourcesMissing
}
func (unavailableSources) ReviewProposals(context.Context, string, seam.OpaqueID) ([]ProposalRow, error) {
	return nil, errRunSourcesMissing
}
func (unavailableSources) ReviewProposal(context.Context, seam.OpaqueID, string, seam.OpaqueID) (ProposalRow, error) {
	return ProposalRow{}, errRunSourcesMissing
}
func (unavailableSources) LatestReviewAction(context.Context, seam.OpaqueID, ...string) (ReviewActionRow, bool, error) {
	return ReviewActionRow{}, false, errRunSourcesMissing
}
func (unavailableSources) LogExports(context.Context, string, seam.OpaqueID) ([]LogExportRow, error) {
	return nil, errRunSourcesMissing
}

// Migration is kept only so host composition still compiles; the run
// artifact catalog has no tables any more. Wave C deletes it and its caller.
func Migration() ledger.Migration {
	return ledger.Migration{Version: 100, Name: "jobs-run-artifacts"}
}
