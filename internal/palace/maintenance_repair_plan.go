package palace

// maintenance_repair_plan.go - W-native. Reference only:
// internal/agent/tools/palace/palace_maintenance.go (deriveSubject and the scoped
// repairEntry selection). Named split of maintenance_repair.go: this file selects
// the targets and decides each one's disposition and proposed value.

import (
	"context"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maintenanceRepairPlan is one plan, built from a View and used within the call.
type maintenanceRepairPlan struct {
	generation  Generation
	targets     []seam.PalaceMaintenanceRepairTarget
	dangling    []seam.PalaceMaintenanceDanglingEdge
	wouldRepair int
	skipped     int
}

// receipt renders the plan into a reply shell the caller stamps with an outcome.
func (plan maintenanceRepairPlan) receipt(in seam.PalaceMaintenanceRepairRequest) seam.PalaceMaintenanceRepairReceipt {
	return seam.PalaceMaintenanceRepairReceipt{
		Database: in.Database, Action: in.Action,
		Generation: maintenanceGenerationWire(plan.generation),
		Planned:    len(plan.targets), Skipped: plan.skipped,
		Targets: plan.targets, DanglingEdges: plan.dangling,
		AddOnly: true,
	}
}

// repairPlan freezes the selection for one request over one View. An explicit ids
// list is honored exactly — including ids that do not exist, which come back
// not_found rather than being dropped — and an absent list selects every memory
// whose Subject is empty. Order is ascending id in both cases.
func (m *MaintenanceService) repairPlan(ctx context.Context, view View, in seam.PalaceMaintenanceRepairRequest) (maintenanceRepairPlan, error) {
	plan := maintenanceRepairPlan{generation: view.Generation()}
	if in.Action == seam.PalaceMaintenanceActionPruneEdges {
		dangling, err := maintenanceDanglingEdges(ctx, view)
		if err != nil {
			return maintenanceRepairPlan{}, err
		}
		plan.dangling = dangling
		plan.targets = make([]seam.PalaceMaintenanceRepairTarget, 0)
		return plan, nil
	}

	targets := make([]seam.PalaceMaintenanceRepairTarget, 0)
	if len(in.IDs) > 0 {
		ids := append([]int64(nil), in.IDs...)
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		seen := make(map[int64]struct{}, len(ids))
		for _, id := range ids {
			if _, duplicate := seen[id]; duplicate {
				continue
			}
			seen[id] = struct{}{}
			memory, ok := view.Memory(id)
			if !ok {
				targets = append(targets, seam.PalaceMaintenanceRepairTarget{MemoryID: id,
					Disposition: seam.PalaceMaintenanceDispositionNotFound,
					Reason:      "the memory is not in this database"})
				continue
			}
			targets = append(targets, maintenanceRepairTarget(memory))
		}
	} else {
		err := view.EachMemory(ctx, func(memory Memory) bool {
			if memory.Subject != "" {
				return true
			}
			targets = append(targets, maintenanceRepairTarget(memory))
			return true
		})
		if err != nil {
			return maintenanceRepairPlan{}, err
		}
	}

	plan.targets = targets
	for _, target := range targets {
		switch target.Disposition {
		case seam.PalaceMaintenanceDispositionWouldRepair:
			plan.wouldRepair++
		default:
			plan.skipped++
		}
	}
	return plan, nil
}

// maintenanceRepairTarget decides one memory's disposition and its proposed value.
// A non-empty Subject is a named skip, never a candidate: repair_subjects only fills
// an empty subject.
func maintenanceRepairTarget(memory Memory) seam.PalaceMaintenanceRepairTarget {
	target := seam.PalaceMaintenanceRepairTarget{MemoryID: memory.ID,
		ObservedUpdated: authorityTimeWire(memory.UpdatedAt)}
	if memory.Subject != "" {
		target.Disposition = seam.PalaceMaintenanceDispositionSkipped
		target.Reason = "subject is not empty — repair_subjects only fills an empty subject, never overwrites one"
		return target
	}
	target.Disposition = seam.PalaceMaintenanceDispositionWouldRepair
	target.ProposedSubject = maintenanceDeriveSubject(memory.Content)
	target.ContentPreview = maintenancePreview(memory.Content, maintenancePreviewRunes)
	return target
}

// maintenanceDeriveSubject produces the deterministic mechanical fallback subject:
// the content's first ~80 runes backed off to the nearest word boundary behind a
// marker naming it machine-derived, or an explicit empty-content marker. This is the
// quarry's deriveSubject, unchanged, and the reason it is mechanical is that this
// path has NO MODEL ACCESS — inventing a subject by summarizing or guessing intent
// is not on the table, so the only honest fallback is "here is literally how this
// memory starts."
func maintenanceDeriveSubject(content string) string {
	collapsed := strings.Join(strings.Fields(content), " ")
	if collapsed == "" {
		return maintenanceAutoSubjectPrefix + "(empty content)"
	}
	runes := []rune(collapsed)
	if len(runes) <= maintenanceAutoSubjectRunes {
		return maintenanceAutoSubjectPrefix + collapsed
	}
	cut := string(runes[:maintenanceAutoSubjectRunes])
	if index := strings.LastIndexByte(cut, ' '); index > 0 {
		cut = cut[:index]
	}
	return maintenanceAutoSubjectPrefix + cut + "…"
}

// maintenanceDanglingEdges reports every intra-database edge row whose endpoint no
// longer resolves to a memory. prune_edges returns exactly this and removes nothing.
func maintenanceDanglingEdges(ctx context.Context, view View) ([]seam.PalaceMaintenanceDanglingEdge, error) {
	present := make(map[int64]struct{}, view.MemoryCount())
	if err := view.EachMemory(ctx, func(memory Memory) bool {
		present[memory.ID] = struct{}{}
		return true
	}); err != nil {
		return nil, err
	}
	out := make([]seam.PalaceMaintenanceDanglingEdge, 0)
	if err := view.EachEdge(ctx, func(edge Edge) bool {
		_, haveSource := present[edge.SourceID]
		_, haveTarget := present[edge.TargetID]
		if haveSource && haveTarget {
			return true
		}
		out = append(out, seam.PalaceMaintenanceDanglingEdge{
			SourceID: edge.SourceID, TargetID: edge.TargetID, RelationType: edge.RelationType,
			Class: int(edge.Class), MissingSource: !haveSource, MissingTarget: !haveTarget,
			Evidence: legacyGraphRowEvidence(LegacyRowFromEdge(view.Database(), edge)),
		})
		return true
	}); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SourceID != out[j].SourceID {
			return out[i].SourceID < out[j].SourceID
		}
		if out[i].TargetID != out[j].TargetID {
			return out[i].TargetID < out[j].TargetID
		}
		return out[i].RelationType < out[j].RelationType
	})
	return out, nil
}
