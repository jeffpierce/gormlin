package palacemaintenance

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestMaintenanceResultsMarkUntrustedData(t *testing.T) {
	targets := make([]seam.PalaceMaintenanceRepairTarget, 2200)
	for i := range targets {
		targets[i] = seam.PalaceMaintenanceRepairTarget{MemoryID: int64(i + 1), ContentPreview: strings.Repeat("user data ", 12)}
	}
	service := &recordingMaintenance{
		audit:   seam.PalaceMaintenanceAudit{EmptySubjects: []seam.PalaceMaintenanceEmptySubject{{ContentPreview: "user data"}}},
		receipt: seam.PalaceMaintenanceRepairReceipt{Outcome: "applied", Repaired: len(targets), Targets: targets},
	}
	for _, args := range []string{`{"action":"audit","database":"main"}`, `{"action":"repair","database":"main","repair_action":"repair_subjects"}`} {
		result, err := callMaintenance(t, service, args)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Content) > resultBound || !strings.HasPrefix(result.Content, `{"untrusted_data":true,`) || len(result.Blocks) != 1 ||
			result.Blocks[0].Type != tools.BlockTypeJSON || result.Blocks[0].Text != result.Content || string(result.Blocks[0].Data) != result.Content {
			t.Fatalf("invalid bounded untrusted result for %s", args)
		}
		var decoded struct {
			UntrustedData bool `json:"untrusted_data"`
			Receipt       struct {
				Outcome  string `json:"outcome"`
				Repaired int    `json:"repaired"`
			} `json:"receipt"`
			Details struct {
				Truncated    bool `json:"truncated"`
				TotalTargets int  `json:"total_targets"`
			} `json:"details"`
		}
		if err := json.Unmarshal([]byte(result.Content), &decoded); err != nil || !decoded.UntrustedData {
			t.Fatalf("invalid result marker for %s: %v", args, err)
		}
		if strings.Contains(args, `"repair"`) && (decoded.Receipt.Outcome != "applied" || decoded.Receipt.Repaired != len(targets) ||
			!decoded.Details.Truncated || decoded.Details.TotalTargets != len(targets)) {
			t.Fatalf("committed repair outcome was lost: %+v", decoded)
		}
	}
}
