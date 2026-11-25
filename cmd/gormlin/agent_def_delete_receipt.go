package main

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// agentDefDeleteReceipts names the agent that leaves the roster when the
// operator's Palace memory write deletes an agent_def (Admin > Agents' Delete
// on an unreadable agent, or the Memory Bank). The write itself and its
// refusals are the Store's; it deletes the entry as stored now.
type agentDefDeleteReceipts struct {
	seam.PalaceMemoryService
	configuration *config.Authority
	log           *slog.Logger
}

// wrap returns inner with the receipt, or nil for an unwired surface so the
// bridge route still refuses it as unavailable.
func (w agentDefDeleteReceipts) wrap(inner seam.PalaceMemoryService) seam.PalaceMemoryService {
	if inner == nil || w.log == nil {
		return inner
	}
	w.PalaceMemoryService = inner
	return w
}

func (w agentDefDeleteReceipts) MutateMemory(ctx context.Context, in seam.PalaceMemoryMutation) (seam.PalaceMemoryReceipt, error) {
	out, err := w.PalaceMemoryService.MutateMemory(ctx, in)
	if err != nil || in.Action != "delete" || in.Database != palacestore.AgentsDatabase || out.Memory.MemoryType != "agent_def" {
		return out, err
	}
	var revision uint64
	if w.configuration != nil {
		if snapshot, readErr := w.configuration.Read(ctx); readErr == nil {
			revision = snapshot.Revision
		}
	}
	w.log.Info("agent definition deleted", "module", "agents", "receipt", true, "standing_agent_id", out.Memory.Subject,
		"agent_def_entry", out.Memory.ID, "replaced_updated_at", out.ReplacedUpdatedAt, "config_revision", revision, "command_id", in.CommandID, "outcome", "deleted")
	return out, nil
}
