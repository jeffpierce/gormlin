package codex

import "github.com/jeffpierce/gormlin/internal/seam"

// ReplaysHistoryFor tells the message authority whether this dispatch sends
// Gormlin's committed history. A resumed native thread already holds it, so
// only an import sends history (buildContextInputs). prepareSession can still
// switch a resume to an import, so the authority hydrates history either way
// and reports a history image trim only after Dispatch shows an import.
func (*Adapter) ReplaysHistoryFor(req seam.DispatchRequest) bool { return replaysHistory(req) }

// ReplaysHistoryFor is propagated through the operation-scoped factory.
func (*FactoryAdapter) ReplaysHistoryFor(req seam.DispatchRequest) bool { return replaysHistory(req) }

// ReplaysHistoryFor is propagated through the production managed wrapper.
func (*ManagedAdapter) ReplaysHistoryFor(req seam.DispatchRequest) bool { return replaysHistory(req) }

func replaysHistory(req seam.DispatchRequest) bool {
	return req.Continuation == nil || req.Continuation.Decision.Mode == seam.ContinuationImport
}
