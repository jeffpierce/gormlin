package providerruntime

import "github.com/jeffpierce/gormlin/internal/seam"

const codexAppServerRouteTypeID = "RT-OPENAI-SUBSCRIPTION-APPSERVER"

func isZeroNativeHome(value seam.NativeHomeAffinity) bool {
	return value == (seam.NativeHomeAffinity{})
}

func nativeHomeForCredential(binding seam.BindingCoordinate, authClass seam.AuthClass, credential seam.CredentialHandle, pinID string, pinRevision int64) (seam.NativeHomeAffinity, bool, error) {
	if _, ok := credential.(seam.CodexProtocolCredential); !ok {
		return seam.NativeHomeAffinity{}, false, nil
	}
	if binding.RouteTypeID != codexAppServerRouteTypeID || binding.ExecutionMode != seam.ExecutionModeNativeAgent || authClass != seam.AuthClassSubscriptionOAuth || credential.AuthClass() != seam.AuthClassSubscriptionOAuth {
		return seam.NativeHomeAffinity{}, true, runtimeError("ERR-RUNTIME-NATIVE-HOME-ROUTE", "captured credential is not bound to the Codex app-server OAuth route")
	}
	affinity, err := seam.NewCodexAccountHomeAffinity(binding.AccountID)
	if err != nil {
		return seam.NativeHomeAffinity{}, true, runtimeError("ERR-RUNTIME-NATIVE-HOME-ACCOUNT", "captured credential account identity is invalid")
	}
	return affinity, true, nil
}

func validateNativeHome(binding PreparedBinding) error {
	expected, captured, err := nativeHomeForCredential(binding.Binding, binding.ExpectedAuthClass, binding.Credential, binding.PinID, binding.PinRevision)
	if err != nil {
		return err
	}
	reported, reportedByAdapter, adapterOK := adapterNativeHome(binding.Adapter)
	if !adapterOK {
		return runtimeError("ERR-RUNTIME-NATIVE-HOME-ADAPTER", "adapter native home capability failed")
	}
	if !isZeroNativeHome(binding.NativeHome) && binding.NativeHome.Validate() != nil {
		return runtimeError("ERR-RUNTIME-NATIVE-HOME-MALFORMED", "native home affinity is malformed")
	}
	if !captured {
		if !isZeroNativeHome(binding.NativeHome) {
			return runtimeError("ERR-RUNTIME-NATIVE-HOME-UNEXPECTED", "non-captured credentials cannot select a native home")
		}
		if reportedByAdapter && !reported.IsZero() {
			return runtimeError("ERR-RUNTIME-NATIVE-HOME-UNEXPECTED", "non-captured adapters cannot report a native home")
		}
		return nil
	}
	if isZeroNativeHome(binding.NativeHome) {
		return runtimeError("ERR-RUNTIME-NATIVE-HOME-MISSING", "captured credentials require a native home affinity")
	}
	if binding.NativeHome != expected {
		return runtimeError("ERR-RUNTIME-NATIVE-HOME-MISMATCH", "native home affinity does not match the selected Gormlin account")
	}
	if !reportedByAdapter || reported.IsZero() {
		return runtimeError("ERR-RUNTIME-NATIVE-HOME-MISSING", "captured adapters must report their native home affinity")
	}
	if reported.Validate() != nil || reported != expected {
		return runtimeError("ERR-RUNTIME-NATIVE-HOME-MISMATCH", "adapter native home affinity does not match the selected Gormlin account")
	}
	return nil
}

func adapterNativeHome(adapter seam.ProviderAdapter) (value seam.NativeHomeAffinity, present, ok bool) {
	ok = true
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	provider, present := adapter.(seam.NativeHomeProvider)
	if !present {
		return seam.NativeHomeAffinity{}, false, true
	}
	return provider.NativeHomeAffinity(), true, true
}
