package managedbroker

import (
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type processKey struct {
	path               string
	affinity           seam.NativeHomeAffinity
	route              route
	routeType, account seam.OpaqueID
	reference          seam.CredentialReferenceID
	generation         int64
	source             string
	auth               seam.AuthClass
	fingerprint        string
}

func (c *Coordinator) validate(s Spec, launchers ...*managedprocess.Launcher) (processKey, error) {
	var k processKey
	launcher := c.launcher
	if len(launchers) > 0 {
		launcher = launchers[0]
	}
	if s.Home == nil || !identifier(s.OperationID) || !identifier(s.TraceID) {
		return k, failure("spec_identity_invalid")
	}
	if s.Kind == "dispatch" && s.ObserveLateUsage != nil && !validUsageRetention(s.RetainedUsage) {
		return k, failure("usage_retention_descriptor_required")
	}
	switch s.Kind {
	case "dispatch":
		if s.TurnID != "" {
			return k, failure("dispatch_turn_prebound")
		}
	case "model-discovery":
		if s.ThreadID != "" || s.TurnID != "" {
			return k, failure("model_discovery_native_coordinates_forbidden")
		}
	case "inspect", "preview", "stop", "context-compaction":
		if !identifier(s.ThreadID) || !identifier(s.TurnID) {
			return k, failure("recovery_coordinates_missing")
		}
	default:
		return k, failure("participant_kind_invalid")
	}
	if (s.ThreadID != "" && !identifier(s.ThreadID)) || (s.TurnID != "" && !identifier(s.TurnID)) || (s.TurnID != "" && s.ThreadID == "") {
		return k, failure("native_coordinates_invalid")
	}
	a, v, binding := s.Home.Affinity(), s.Admission.Binding, s.Binding
	credential, ok := v.Credential.(seam.CodexProtocolCredential)
	routeOnlyDiscovery := s.Kind == "model-discovery" && binding.ModelBindingID == "" && binding.VendorModelID == ""
	modelQualified := identifier(string(binding.ModelBindingID)) && binding.VendorModelID != ""
	routeModelQualified := s.RouteModel != nil && s.RouteModel.RouteModelIntent.Complete() &&
		s.RouteModel.ProvenanceValid() && s.RouteModel.BindingProjection() == binding &&
		binding.ModelBindingID == "" && binding.VendorModelID != "" &&
		s.RouteModel.CredentialReference == v.CredentialReference &&
		s.RouteModel.CredentialGeneration == v.CredentialGeneration
	if s.RouteModel != nil && !routeModelQualified {
		return k, failure("route_model_identity_mismatch")
	}
	if a.Validate() != nil || a.AccountID != s.Admission.AccountID || binding.AccountID != a.AccountID ||
		binding.RouteTypeID != "RT-OPENAI-SUBSCRIPTION-APPSERVER" || binding.RouteGeneration <= 0 || !identifier(string(binding.RouteInstanceID)) ||
		binding.ExecutionMode != seam.ExecutionModeNativeAgent || (!routeOnlyDiscovery && !modelQualified && !routeModelQualified) ||
		!ok || credential == nil || v.CredentialReference == "" || credential.ReferenceID() != v.CredentialReference ||
		v.CredentialGeneration <= 0 || credential.Generation() != v.CredentialGeneration || credential.SourceIdentity() == "" ||
		credential.AuthClass() != seam.AuthClassSubscriptionOAuth || v.ExpectedAuthClass != seam.AuthClassSubscriptionOAuth {
		return k, failure("admission_identity_mismatch")
	}
	path := filepath.Clean(s.Home.Path())
	if !filepath.IsAbs(path) {
		return k, failure("home_path_invalid")
	}
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return processKey{path: path, affinity: a, route: route{binding.RouteInstanceID, int64(binding.RouteGeneration)},
		routeType: binding.RouteTypeID, account: binding.AccountID, reference: v.CredentialReference,
		generation: v.CredentialGeneration, source: credential.SourceIdentity(), auth: credential.AuthClass(), fingerprint: launcher.Fingerprint()}, nil
}

func identifier(s string) bool {
	return s != "" && len(s) <= 256 && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}
