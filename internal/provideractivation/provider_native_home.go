package provideractivation

import (
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const codexAppServerRouteTypeID = "RT-OPENAI-SUBSCRIPTION-APPSERVER"

func isZeroNativeHome(value seam.NativeHomeAffinity) bool {
	return value == (seam.NativeHomeAffinity{})
}

func deriveNativeHome(route providerconfig.Route, bindings []seam.BindingCoordinate, view credentialauthority.PreparedBindingView) (seam.NativeHomeAffinity, error) {
	if _, ok := view.Credential.(seam.CodexProtocolCredential); !ok {
		return seam.NativeHomeAffinity{}, nil
	}
	if route.TypeID != codexAppServerRouteTypeID || route.AccountID == "" || view.ExpectedAuthClass != seam.AuthClassSubscriptionOAuth || view.Credential.AuthClass() != seam.AuthClassSubscriptionOAuth {
		return seam.NativeHomeAffinity{}, failure("native_home_route_invalid")
	}
	if len(bindings) == 0 && !providerconfig.RouteAllowsMode(route, seam.ExecutionModeNativeAgent, nil) {
		return seam.NativeHomeAffinity{}, failure("native_home_route_invalid")
	}
	for _, binding := range bindings {
		if binding.AccountID != seam.OpaqueID(route.AccountID) || binding.RouteTypeID != codexAppServerRouteTypeID || binding.ExecutionMode != seam.ExecutionModeNativeAgent {
			return seam.NativeHomeAffinity{}, failure("native_home_route_invalid")
		}
	}
	affinity, err := seam.NewCodexAccountHomeAffinity(seam.OpaqueID(route.AccountID))
	if err != nil {
		return seam.NativeHomeAffinity{}, failure("native_home_account_invalid")
	}
	return affinity, nil
}

func deriveNativeHomeForBinding(binding seam.BindingCoordinate, view credentialauthority.PreparedBindingView) (seam.NativeHomeAffinity, error) {
	if _, ok := view.Credential.(seam.CodexProtocolCredential); !ok {
		return seam.NativeHomeAffinity{}, nil
	}
	if binding.RouteTypeID != codexAppServerRouteTypeID || binding.ExecutionMode != seam.ExecutionModeNativeAgent || view.ExpectedAuthClass != seam.AuthClassSubscriptionOAuth || view.Credential.AuthClass() != seam.AuthClassSubscriptionOAuth {
		return seam.NativeHomeAffinity{}, failure("prepared_native_home_route_invalid")
	}
	affinity, err := seam.NewCodexAccountHomeAffinity(binding.AccountID)
	if err != nil {
		return seam.NativeHomeAffinity{}, failure("prepared_native_home_account_invalid")
	}
	return affinity, nil
}

func adapterNativeHomeMatches(adapter seam.ProviderAdapter, expected seam.NativeHomeAffinity) (matched bool) {
	defer func() {
		if recover() != nil {
			matched = false
		}
	}()
	provider, ok := adapter.(seam.NativeHomeProvider)
	if !ok {
		return isZeroNativeHome(expected)
	}
	actual := provider.NativeHomeAffinity()
	if !isZeroNativeHome(actual) && actual.Validate() != nil {
		return false
	}
	return actual == expected
}
