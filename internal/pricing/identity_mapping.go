package pricing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type identityMapping struct {
	Authority       string
	ErrorCause      string
	IdentityCount   int
	MappedRateCount int
	UnmappedCount   int
	Fingerprint     string
	// Unmapped names for debug: inventory model IDs with no published rate and
	// published rate names with no inventory model.
	InventoryWithoutRate []string
	RateWithoutInventory []string
}

func mapPricingIdentities(ctx context.Context, vendor string, rates []parsedRate, inventory seam.PricingModelInventory) ([]parsedRate, identityMapping) {
	result := identityMapping{Authority: "absent", UnmappedCount: len(rates)}
	if inventory == nil {
		applyPublishedIDs(vendor, rates)
		return rates, countMapped(result, vendor, rates)
	}
	identities, err := inventory.ExactPricingIdentities(ctx, vendor)
	if err != nil {
		result.Authority = "error"
		result.ErrorCause = "inventory_lookup_failed"
		applyPublishedIDs(vendor, rates)
		return rates, countMapped(result, vendor, rates)
	}
	result.Authority = "present"
	result.IdentityCount = len(identities)
	result.Fingerprint = identityFingerprint(identities)
	if vendor == "ollama" {
		return mapOllamaPricingIdentities(result, rates, identities)
	}
	matchedIDs, matchedRates := map[string]bool{}, map[string]bool{}
	for i := range rates {
		matches := make([]seam.PricingModelIdentity, 0, 1)
		for _, identity := range identities {
			if exactIdentity(vendor, rates[i], identity) {
				matches = append(matches, identity)
			}
		}
		if len(matches) == 1 {
			identity := matches[0]
			rate := &rates[i].rate
			rate.VendorModelID = identity.VendorModelID
			rate.ModelDisplayName = identity.DisplayName
			rate.ModelObservationID = identity.ObservationID
			rate.ModelDocumentationURL = identity.DocumentationURL
			matchedIDs[identity.VendorModelID] = true
			matchedRates[rates[i].identityKey] = true
		}
	}
	applyPublishedIDs(vendor, rates)
	result.InventoryWithoutRate, result.RateWithoutInventory = unmappedNames(identities, rates, matchedIDs, matchedRates)
	return rates, countMapped(result, vendor, rates)
}

func unmappedNames(identities []seam.PricingModelIdentity, rates []parsedRate, matchedIDs, matchedRates map[string]bool) ([]string, []string) {
	inv, pub := map[string]bool{}, map[string]bool{}
	for _, id := range identities {
		if id.VendorModelID != "" && !matchedIDs[id.VendorModelID] {
			inv[id.VendorModelID] = true
		}
	}
	for _, r := range rates {
		if !matchedRates[r.identityKey] {
			pub[r.identityKey] = true
		}
	}
	return sortedKeys(inv), sortedKeys(pub)
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func capNames(names []string, limit int) (string, int) {
	if len(names) <= limit {
		return strings.Join(names, ","), 0
	}
	return strings.Join(names[:limit], ","), len(names) - limit
}

func applyPublishedIDs(vendor string, rates []parsedRate) {
	for i := range rates {
		rates[i].rate.VendorID = vendor
		if vendor == "openai" && rates[i].rate.VendorModelID == "" {
			rates[i].rate.VendorModelID = rates[i].identityKey
		}
		if vendor == "gemini" && rates[i].rate.VendorModelID == "" {
			rates[i].rate.VendorModelID = "models/" + rates[i].identityKey
		}
		// Ollama published names are not observed daemon IDs. Keep the exact ID
		// empty so the documented cloud-tag normalization remains available.
	}
}

func mapOllamaPricingIdentities(result identityMapping, rates []parsedRate, identities []seam.PricingModelIdentity) ([]parsedRate, identityMapping) {
	mappedIDs, mappedRates := map[string]bool{}, map[string]bool{}
	joined := make([]parsedRate, 0, len(rates))
	for _, item := range rates {
		itemMapped := false
		seenModelIDs := map[string]bool{}
		for _, identity := range identities {
			if identity.VendorID != "ollama" || identity.VendorModelID == "" || identity.DisplayName == "" || identity.ObservationID == "" || ollamaPricingModelID(identity.VendorModelID) != item.identityKey {
				continue
			}
			if seenModelIDs[identity.VendorModelID] {
				continue
			}
			seenModelIDs[identity.VendorModelID] = true
			mapped := item
			mapped.rate.VendorModelID = identity.VendorModelID
			mapped.rate.ModelDisplayName = identity.DisplayName
			mapped.rate.ModelObservationID = identity.ObservationID
			mappedIDs[identity.VendorModelID] = true
			mappedRates[item.identityKey] = true
			joined = append(joined, mapped)
			itemMapped = true
		}
		if !itemMapped {
			joined = append(joined, item)
		}
	}
	result.InventoryWithoutRate, result.RateWithoutInventory = unmappedNames(identities, rates, mappedIDs, mappedRates)
	return joined, countMapped(result, "ollama", joined)
}

// ollamaPricingModelID maps a daemon cloud tag to the pricing table's name:
// "glm-5.3-flash:cloud" -> "glm-5.3-flash", "gpt-oss:120b-cloud" -> "gpt-oss:120b".
func ollamaPricingModelID(model string) string {
	model = strings.TrimSuffix(model, ":cloud")
	if i := strings.LastIndex(model, ":"); i >= 0 {
		model = model[:i+1] + strings.TrimSuffix(model[i+1:], "-cloud")
	}
	return model
}

func countMapped(result identityMapping, vendor string, rates []parsedRate) identityMapping {
	result.MappedRateCount = 0
	for _, item := range rates {
		rate := item.rate
		if rate.VendorModelID == "" {
			continue
		}
		if vendor == "anthropic" && (rate.ModelDisplayName == "" || rate.ModelObservationID == "") {
			continue
		}
		result.MappedRateCount++
	}
	result.UnmappedCount = len(rates) - result.MappedRateCount
	return result
}

// IdentityRefreshNeed only asks whether an exact current inventory identity
// already has a published row by the same exact display name but that row was
// saved without its identity tuple. It never infers a model alias.
type IdentityRefreshNeed struct {
	Needed               bool
	SnapshotID           seam.OpaqueID
	SourceFingerprint    string
	InventoryFingerprint string
	RecoverableRateCount int
	IdentityCount        int
}

func (s *Store) IdentityRefreshNeed(ctx context.Context, vendor string) (IdentityRefreshNeed, error) {
	snapshot, err := s.latestSnapshot(ctx, vendor)
	if err != nil {
		return IdentityRefreshNeed{}, err
	}
	if snapshot == nil {
		return IdentityRefreshNeed{}, nil
	}
	need := IdentityRefreshNeed{SnapshotID: snapshot.SnapshotID, SourceFingerprint: snapshot.ContentSHA256}
	if s.inventory == nil {
		return need, fmt.Errorf("pricing: model inventory authority absent")
	}
	identities, err := s.inventory.ExactPricingIdentities(ctx, vendor)
	if err != nil {
		return need, fmt.Errorf("pricing: model identity lookup failed")
	}
	need.IdentityCount = len(identities)
	need.InventoryFingerprint = identityFingerprint(identities)
	for _, rate := range snapshot.Rates {
		if rate.ModelDisplayName == "" {
			continue
		}
		var matched *seam.PricingModelIdentity
		matchCount := 0
		for _, identity := range identities {
			if identity.VendorID == vendor && identity.DisplayName == rate.ModelDisplayName && identity.VendorModelID != "" && identity.ObservationID != "" {
				matchCount++
				matched = &identity
			}
		}
		if matchCount == 1 && (rate.VendorModelID != matched.VendorModelID ||
			vendor == "anthropic" && rate.ModelObservationID == "") {
			need.RecoverableRateCount++
		}
	}
	need.Needed = need.RecoverableRateCount > 0
	return need, nil
}

func identityFingerprint(identities []seam.PricingModelIdentity) string {
	keys := make([]string, 0, len(identities))
	seen := make(map[string]struct{}, len(identities))
	for _, item := range identities {
		if item.VendorID == "" || item.VendorModelID == "" || item.DisplayName == "" {
			continue
		}
		key := item.VendorID + "\x00" + item.VendorModelID + "\x00" + item.DisplayName
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	sum := sha256.Sum256([]byte(strings.Join(keys, "\n")))
	return hex.EncodeToString(sum[:])
}
