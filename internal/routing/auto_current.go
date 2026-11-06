package routing

import (
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// tiered is one listed model the tier map places.
type tiered struct {
	id      string
	family  string
	version []int
	vendor  string
	level   int
	order   int // listing position
}

// currentModels sorts the route's chat models into levels by the tier map
// and keeps only the newest version of each family (Jeff, 2026-11-05 18:03:
// older models are not considered). Equal versions keep the first listed.
// Every model left out is appended to excluded with its reason; chat counts
// the listed chat models.
func currentModels(models []seam.ProviderModel, routeVendor string, excluded *[]AutoExclusion) (byLevel [Levels][]tiered, chat int) {
	newest := map[string]tiered{}
	var families []string
	var placed []tiered
	for i, model := range models {
		if model.ChatUnsupported() {
			continue
		}
		chat++
		switch {
		case model.UnavailableReason != "":
			*excluded = append(*excluded, AutoExclusion{ModelID: model.ID, Reason: ExcludedUnavailable + ": " + model.UnavailableReason})
			continue
		case model.Capabilities != nil && model.Capabilities.ToolCalling != nil && !*model.Capabilities.ToolCalling:
			*excluded = append(*excluded, AutoExclusion{ModelID: model.ID, Reason: ExcludedNoToolCalling})
			continue
		}
		name := ParseModel(model.ID)
		row, ok, _ := catalog.ModelTierFor(name.Family)
		if !ok {
			*excluded = append(*excluded, AutoExclusion{ModelID: model.ID, Reason: fmt.Sprintf("%s: family %q", ExcludedNotInMap, name.Family)})
			continue
		}
		vendor := row.Vendor
		if vendor == "*" {
			vendor = name.HostVendor
			if vendor == "" {
				vendor = routeVendor
			}
		}
		t := tiered{id: model.ID, family: name.Family, version: name.Version, vendor: vendor, level: row.Level, order: i}
		placed = append(placed, t)
		best, seen := newest[t.family]
		if !seen {
			families = append(families, t.family)
		}
		if !seen || newerVersion(t.version, best.version) {
			newest[t.family] = t
		}
	}
	for _, t := range placed {
		best := newest[t.family]
		switch {
		case t.id == best.id:
		case newerVersion(best.version, t.version):
			*excluded = append(*excluded, AutoExclusion{ModelID: t.id, Reason: fmt.Sprintf("%s: %s (%s %s over %s)",
				ExcludedSuperseded, best.id, t.family, versionText(best.version), versionText(t.version))})
		default:
			*excluded = append(*excluded, AutoExclusion{ModelID: t.id, Reason: ExcludedSameVersion + ": " + best.id})
		}
	}
	for _, family := range families {
		t := newest[family]
		byLevel[t.level] = append(byLevel[t.level], t)
	}
	for level := range byLevel {
		sort.SliceStable(byLevel[level], func(a, b int) bool { return byLevel[level][a].order < byLevel[level][b].order })
	}
	return byLevel, chat
}

// pickByVendor picks one of a level's current models by the operator's
// vendor preference: the vendor listed first wins, vendors not listed come
// after, and two models of one vendor keep the listing order. The others are
// appended to excluded naming the pick.
func pickByVendor(candidates []tiered, vendorOrder []string, excluded *[]AutoExclusion) (tiered, bool) {
	if len(candidates) == 0 {
		return tiered{}, false
	}
	rank := func(vendor string) int {
		for i, v := range vendorOrder {
			if v == vendor {
				return i
			}
		}
		return len(vendorOrder)
	}
	best := candidates[0]
	for _, c := range candidates[1:] {
		if rank(c.vendor) < rank(best.vendor) {
			best = c
		}
	}
	for _, c := range candidates {
		switch {
		case c.id == best.id:
		case c.vendor == best.vendor:
			*excluded = append(*excluded, AutoExclusion{ModelID: c.id, Reason: fmt.Sprintf("%s: level %d is %s (same vendor %s, listed first)",
				ExcludedVendorOrder, best.level, best.id, vendorName(c.vendor))})
		default:
			*excluded = append(*excluded, AutoExclusion{ModelID: c.id, Reason: fmt.Sprintf("%s: level %d is %s (%s preferred over %s)",
				ExcludedVendorOrder, best.level, best.id, vendorName(best.vendor), vendorName(c.vendor))})
		}
	}
	return best, true
}

func vendorName(v string) string {
	if v == "" {
		return "unknown vendor"
	}
	return v
}
