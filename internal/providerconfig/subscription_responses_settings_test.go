package providerconfig

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialclass"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSubscriptionResponsesRouteContract(t *testing.T) {
	route, ok := NewRegistry().Lookup(RouteTypeOpenAISubscriptionResponses)
	if !ok {
		t.Fatal("subscription Responses route is not registered")
	}
	q, qualified := credentialclass.Lookup(route.CredentialClass)
	if !qualified || q.ExpectedAuthClass != seam.AuthClassSubscriptionOAuth || q.HandleKind != "http" {
		t.Fatal("subscription Responses route requires an HTTP subscription OAuth qualification")
	}
	if route.VendorID != "VENDOR-OPENAI" || route.Transport != "direct-http" ||
		route.CredentialClass != "openai-siwc-subscription-session" ||
		route.IntendedBillingClass != BillingSubscription ||
		!route.Allows(seam.ExecutionModeOrdinary) || route.Allows(seam.ExecutionModeNativeAgent) {
		t.Fatalf("unexpected subscription Responses descriptor: %+v", route)
	}
	for _, tc := range []struct {
		baseURL string
		valid   bool
	}{
		{"https://api.openai.com", true},
		{"https://api.openai.com/v1", false},
		{"https://other.example", false},
		{"http://api.openai.com", false},
	} {
		raw, _ := json.Marshal(httpSettings{SchemaVersion: SchemaVersion, BaseURL: tc.baseURL})
		err := route.ValidateSettings(raw)
		if (err == nil) != tc.valid {
			t.Errorf("base_url %q: error = %v, want valid = %v", tc.baseURL, err, tc.valid)
		}
	}
	if err := route.ValidateSettings(json.RawMessage(`{"schema_version":1,"base_url":"https://api.openai.com","unknown":1}`)); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("unknown settings field accepted: %v", err)
	}
}
