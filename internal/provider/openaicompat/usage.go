package openaicompat

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// usageWire is the Chat Completions usage object plus the cost some hosts
// (OpenRouter) report with it.
type usageWire struct {
	openai.ChatUsage
	Cost *float64 `json:"cost"`
}

// usageView builds the seam usage. A host-reported cost is kept as the observed
// fact host_reported_cost; it is never an estimate and never replaces one.
func usageView(u *usageWire) (*seam.Usage, error) {
	if u == nil {
		return nil, nil
	}
	usage, err := openai.ChatUsageView(&u.ChatUsage, source)
	if err != nil || u.Cost == nil {
		return usage, err
	}
	facts := map[string]any{}
	if usage != nil {
		if err := json.Unmarshal(usage.Facts, &facts); err != nil {
			return nil, err
		}
	} else {
		usage = &seam.Usage{Source: source, Confidence: "provider_reported"}
	}
	facts["host_reported_cost"] = *u.Cost
	if usage.Facts, err = json.Marshal(facts); err != nil {
		return nil, err
	}
	return usage, nil
}
