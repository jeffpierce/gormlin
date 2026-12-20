package openai

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type subscriptionToolsKey struct{}

func subscriptionToolContext(ctx context.Context, body []byte) context.Context {
	var wire struct {
		Tools []struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"tools"`
	}
	_ = json.Unmarshal(body, &wire)
	names := make(map[string]bool)
	for _, ns := range wire.Tools {
		for _, tool := range ns.Tools {
			names[tool.Name] = true
		}
	}
	return context.WithValue(ctx, subscriptionToolsKey{}, names)
}

func validSubscriptionCall(ctx context.Context, item responsesOutputItem) bool {
	names, ok := ctx.Value(subscriptionToolsKey{}).(map[string]bool)
	return ok && item.Namespace == "gormlin" && names[item.Name]
}

var _ seam.ProviderAdapter = (*Adapter)(nil)
