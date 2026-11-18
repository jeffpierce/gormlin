package codex

import "github.com/jeffpierce/gormlin/internal/seam"

// ReplaysHistoryFor tells the message authority whether this dispatch sends
// Gormlin's committed history. Codex never gets it: a resumed thread holds
// Codex's own history, and a new thread starts from Gormlin's summary.
func (*Adapter) ReplaysHistoryFor(req seam.DispatchRequest) bool { return replaysHistory(req) }

// ReplaysHistoryFor is propagated through the operation-scoped factory.
func (*FactoryAdapter) ReplaysHistoryFor(req seam.DispatchRequest) bool { return replaysHistory(req) }

// ReplaysHistoryFor is propagated through the production managed wrapper.
func (*ManagedAdapter) ReplaysHistoryFor(req seam.DispatchRequest) bool { return replaysHistory(req) }

func replaysHistory(seam.DispatchRequest) bool { return false }
