package main

import (
	"github.com/jeffpierce/gormlin/internal/message"
	toolsdag "github.com/jeffpierce/gormlin/internal/tools/dag"
	toolsdaghold "github.com/jeffpierce/gormlin/internal/tools/daghold"
	toolsworkerrecovery "github.com/jeffpierce/gormlin/internal/tools/workerrecovery"
)

func (w *windowStartup) registerJobsSystemTools(d windowDeps, normal *windowNormal) {
	w.registry.RegisterRich(toolsworkerrecovery.Definition(), toolsworkerrecovery.Handler(message.NewWorkerRecovery(w.store, normal.dag)))
	w.registry.RegisterOperatorWait(toolsdaghold.Definition(), toolsdaghold.Handler(normal.dag))
	w.registry.RegisterRich(toolsdag.Definition(), toolsdag.Handler(toolsdag.Config{Lifetime: w.ctx, Store: w.store, Control: normal.dag, Reports: normal.dagStore,
		Endpoint: w.surface.Endpoint, ReadConfig: d.configAuthority.Read, QualifyRouteModel: routeModelChoiceReader(d.configAuthority, w.providers.ModelDiscovery)}))
}
