package tools

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RegisterJobsWorkerTool adds a tool the host gives every Jobs worker and no
// one else. It is not part of the catalog a role's tool list is resolved
// against, and neither a role nor a permission tier decides about it: the
// caller being an accepted Jobs worker is its whole admission.
func (r *Registry) RegisterJobsWorkerTool(def ToolDefinition, h RichHandler) {
	warnUnclassifiedDefinition(def, nil)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.byName[def.Name]; !exists {
		r.workerDefs = append(r.workerDefs, def)
	}
	r.byName[def.Name] = registeredHandler{rich: h, jobsWorker: true}
}

// JobsWorkerDefinitions returns the definitions RegisterJobsWorkerTool added.
func (r *Registry) JobsWorkerDefinitions() []ToolDefinition {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ToolDefinition, len(r.workerDefs))
	for i, def := range r.workerDefs {
		out[i] = def
		out[i].InputSchema = append(json.RawMessage(nil), def.InputSchema...)
	}
	return out
}

// IsJobsWorker reports whether an accepted turn is a Jobs worker's own work.
func IsJobsWorker(origin *seam.AcceptedOrigin) bool {
	return origin != nil && origin.Kind == "work" && origin.Work != nil && origin.Work.OriginKind == "child" &&
		origin.Work.Producer.Kind == seam.DAGRunWorkProducerKind
}
