package providerhost

import "github.com/jeffpierce/gormlin/internal/providerconfig"

func accountLabelKind(account providerconfig.Account, desired providerconfig.Desired) string {
	for _, route := range desired.Routes {
		if route.AccountID != account.ID {
			continue
		}
		switch route.TypeID {
		case providerconfig.RouteTypeOpenAIAPIHTTP, providerconfig.RouteTypeGeminiAPIGenerateContent,
			providerconfig.RouteTypeAnthropicAPIMessages:
			return "api_key"
		case providerconfig.RouteTypeAnthropicSubscriptionMessages:
			return "subscription"
		}
	}
	return "no_matching_route"
}
