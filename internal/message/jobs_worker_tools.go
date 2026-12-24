package message

import (
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// withJobsWorkerTools adds the tools the host gives every Jobs worker
// (task_complete) to the definitions its role admitted. The host owns them, so
// no role's list decides about them, and no other turn sees them.
func (a *Authority) withJobsWorkerTools(defs []seam.ToolDefinition, worker bool) []seam.ToolDefinition {
	if !worker || a.toolRegistry == nil {
		return defs
	}
	added := toSeamDefinitions(a.toolRegistry.JobsWorkerDefinitions())
	if len(added) == 0 {
		return defs
	}
	out := append(append(make([]seam.ToolDefinition, 0, len(defs)+len(added)), defs...), added...)
	// Name order keeps the provider's cached prefix stable, as Definitions does.
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
