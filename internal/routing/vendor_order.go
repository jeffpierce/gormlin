package routing

import (
	"context"
	"fmt"
	"regexp"
	"sort"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// VendorOrder is the operator's vendor preference for Auto, most preferred
// first: when one route lists current models of several vendors at one level
// (an aggregator: Haiku, Luna and a Gemini Flash at level 0), the first
// vendor here answers. It is one setting, the vendor_order of the route_pools
// section; Source is "saved" or "default". Default is the order Gormlin uses
// with nothing saved: the vendors of the configured direct accounts in the
// order they were added, then every other vendor the tier map names,
// alphabetically. Vendors is the effective order (saved, then any vendor the
// saved list lacks, in default order).
type VendorOrder struct {
	Vendors []string `json:"vendors"`
	Source  string   `json:"source"`
	Default []string `json:"default"`
}

// Vendor order sources.
const (
	VendorOrderSaved   = "saved"
	VendorOrderDefault = "default"
	maxVendors         = 64
)

var vendorToken = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)

// DirectVendor is the maker a direct provider account serves, in the tier
// map's vendor names; "" for hosts that serve many makers.
func DirectVendor(providerVendorID string) string {
	switch providerVendorID {
	case seam.ProviderVendorAnthropic:
		return "anthropic"
	case seam.ProviderVendorOpenAI:
		return "openai"
	case seam.ProviderVendorGemini:
		return "google"
	}
	return ""
}

// DefaultVendorOrder is direct, deduplicated in order, then the tier map's
// other vendors alphabetically.
func DefaultVendorOrder(direct []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range direct {
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	var rest []string
	for _, v := range catalog.ModelTierVendors() {
		if !seen[v] {
			seen[v] = true
			rest = append(rest, v)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

// EffectiveVendorOrder joins a saved order with the default.
func EffectiveVendorOrder(saved, direct []string) VendorOrder {
	def := DefaultVendorOrder(direct)
	out := VendorOrder{Source: VendorOrderDefault, Default: def, Vendors: def}
	if len(saved) == 0 {
		return out
	}
	seen := map[string]bool{}
	vendors := append([]string(nil), saved...)
	for _, v := range saved {
		seen[v] = true
	}
	for _, v := range def {
		if !seen[v] {
			vendors = append(vendors, v)
		}
	}
	out.Source, out.Vendors = VendorOrderSaved, vendors
	return out
}

// SavedVendorOrder is the saved vendor preference, or nil.
func (s *Store) SavedVendorOrder(context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, err := s.loadDoc()
	return doc.VendorOrder, err
}

// SaveVendorOrder replaces the vendor preference; an empty list goes back to
// the default. Each vendor is a lowercase name, listed once.
func (s *Store) SaveVendorOrder(_ context.Context, vendors []string) error {
	if len(vendors) > maxVendors {
		return fmt.Errorf("at most %d vendors are allowed, got %d", maxVendors, len(vendors))
	}
	seen := map[string]bool{}
	for _, v := range vendors {
		if !vendorToken.MatchString(v) || seen[v] {
			return fmt.Errorf("vendor %q must be a lowercase name (letters, digits, '.', '_', '-'), listed once", v)
		}
		seen[v] = true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	doc, err := s.loadDoc()
	if err != nil {
		return err
	}
	if err := s.sec.Write(sectionName, document{Pools: doc.Pools, VendorOrder: vendors}); err != nil {
		return fmt.Errorf("write route pools: %w", err)
	}
	s.log.Info("routing: vendor preference saved", "receipt", true, "vendor_order", vendors, "reset_to_default", len(vendors) == 0)
	s.changed()
	return nil
}
