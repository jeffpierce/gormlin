package providerhost

import (
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Mapping of the Codex catalog onto the one model row the seam publishes
// (seam.ProviderModel). Vendor data in, candidates out: a returned row is
// something to pick, never a verified credential, a selection, or a binding.

// codexModelRows maps one observed catalog onto the seam's rows.
//
// The pinned id is Model.model, the slug a turn names: the Codex adapter sends
// the bound vendor model id as the `model` field of turn/start
// (internal/provider/codex/adapter.go:193), and ThreadStartParams carries the
// same field, so the value a picked row produces must be the one that request
// accepts. Model.id is the catalog identity and is the fallback when a row
// carries no slug; on the measured CLI the two are equal for every row.
//
// A hidden row is excluded even though the request already asks for
// includeHidden false, because a hidden row is not an offer to make. The
// default row leads, so the list opens on what Codex itself would choose, and
// the provider's own order is otherwise preserved.
//
// Reasoning options are carried as optional effort capabilities. The app-server
// reports native option strings directly, so the projection preserves those
// tokens and the reported default without inferring top-level support. Other
// fields such as inputModalities, serviceTiers, and description remain outside
// this row's current capability contract; Methods keeps its generation-method
// meaning and is not repurposed for modalities.
func codexModelRows(models []appserver.Model) []seam.ProviderModel {
	rows := make([]seam.ProviderModel, 0, len(models))
	defaults := 0
	seen := make(map[string]struct{}, len(models))
	for _, model := range models {
		if model.Hidden {
			continue
		}
		id := codexModelID(model)
		if id == "" {
			continue
		}
		if _, duplicate := seen[id]; duplicate {
			continue
		}
		seen[id] = struct{}{}
		row := seam.ProviderModel{ID: id, DisplayName: strings.TrimSpace(model.DisplayName),
			Capabilities: codexSourceCapabilities(model)}
		if model.IsDefault {
			defaults++
		}
		rows = append(rows, row)
	}
	if defaults == 0 || len(rows) < 2 {
		return rows
	}
	order := make(map[string]bool, len(models))
	for _, model := range models {
		order[codexModelID(model)] = model.IsDefault
	}
	sort.SliceStable(rows, func(a, b int) bool { return order[rows[a].ID] && !order[rows[b].ID] })
	return rows
}

func codexSourceCapabilities(model appserver.Model) *seam.ModelCapabilities {
	effort := &seam.ModelEffortCapability{}
	for _, option := range model.SupportedReasoningEfforts {
		if !seam.ValidReasoningEffort(option.ReasoningEffort) {
			continue
		}
		supported := true
		if effort.Levels == nil {
			effort.Levels = make(map[string]seam.ModelCapabilitySupport)
		}
		effort.Levels[option.ReasoningEffort] = seam.ModelCapabilitySupport{Supported: &supported}
	}
	if seam.ValidReasoningEffort(model.DefaultReasoningEffort) {
		effort.Default = model.DefaultReasoningEffort
	}
	if effort.Levels == nil && effort.Default == "" {
		return nil
	}
	return &seam.ModelCapabilities{Effort: effort}
}

// codexModelID is the one definition of "the value a picked Codex row pins".
func codexModelID(model appserver.Model) string {
	if slug := strings.TrimSpace(model.Model); slug != "" {
		return slug
	}
	return strings.TrimSpace(model.ID)
}
