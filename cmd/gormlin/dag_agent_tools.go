package main

import (
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
	toolsdag "github.com/jeffpierce/gormlin/internal/tools/dag"
	toolsdaghold "github.com/jeffpierce/gormlin/internal/tools/daghold"
	toolsworkerrecovery "github.com/jeffpierce/gormlin/internal/tools/workerrecovery"
)

// registerJobsSystemTools registers the Jobs-system tools; reports is the DAG
// store, where a worker's dag log_completed / log_suggested entries land.
func (w *windowStartup) registerJobsSystemTools(d windowDeps, normal *windowNormal, reports seam.DAGWorkerReports) {
	w.registry.RegisterRich(toolsworkerrecovery.Definition(), toolsworkerrecovery.Handler(message.NewWorkerRecovery(w.store, normal.dag)))
	w.registry.RegisterOperatorWait(toolsdaghold.Definition(), toolsdaghold.Handler(normal.dag))
	w.registry.RegisterRich(toolsdag.Definition(), toolsdag.Handler(toolsdag.Config{Lifetime: w.ctx, Store: w.store, Control: normal.dag, Reports: reports,
		Endpoint: w.surface.Endpoint, ReadConfig: d.configAuthority.Read, QualifyRouteModel: routeModelChoiceReader(d.configAuthority, w.providers.ModelDiscovery)}))
}
