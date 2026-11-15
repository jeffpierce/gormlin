package palacemaintenance

import (
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// A committed mutation must never become a failed tool call merely because its
// diagnostic detail is large. Counts, outcome and generations remain verbatim.
// Detail omission is explicit, including both independently unbounded arrays.
func repairJSON(receipt seam.PalaceMaintenanceRepairReceipt) (tools.ToolResult, error) {
	result := struct {
		UntrustedData bool                                `json:"untrusted_data"`
		Receipt       seam.PalaceMaintenanceRepairReceipt `json:"receipt"`
		Details       struct {
			Truncated             bool   `json:"truncated"`
			TotalTargets          int    `json:"total_targets"`
			ReturnedTargets       int    `json:"returned_targets"`
			TotalDanglingEdges    int    `json:"total_dangling_edges"`
			ReturnedDanglingEdges int    `json:"returned_dangling_edges"`
			Readback              string `json:"readback,omitempty"`
		} `json:"details"`
	}{UntrustedData: true, Receipt: receipt}
	result.Details.TotalTargets = len(receipt.Targets)
	result.Details.TotalDanglingEdges = len(receipt.DanglingEdges)
	for {
		result.Details.ReturnedTargets = len(result.Receipt.Targets)
		result.Details.ReturnedDanglingEdges = len(result.Receipt.DanglingEdges)
		raw, err := tools.MarshalResult(result)
		if err != nil {
			return tools.ToolResult{}, err
		}
		if len(raw) <= resultBound {
			return tools.JSONResult(result)
		}
		result.Details.Truncated = true
		result.Details.Readback = "Repair outcome is final; do not retry for omitted details. Read current entries with palace memory query/get; page remaining findings with maintenance audit offset/limit."
		if len(result.Receipt.Targets) > 0 {
			result.Receipt.Targets = result.Receipt.Targets[:len(result.Receipt.Targets)/2]
		} else if len(result.Receipt.DanglingEdges) > 0 {
			result.Receipt.DanglingEdges = result.Receipt.DanglingEdges[:len(result.Receipt.DanglingEdges)/2]
		} else {
			// Fixed receipt metadata is bounded by the request/service contracts.
			return tools.JSONResult(result)
		}
	}
}
