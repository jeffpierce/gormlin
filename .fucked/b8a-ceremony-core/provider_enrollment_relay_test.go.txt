package bridge

import (
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The packaged H187 enrollment was rejected by this ingress before reaching
// the credential authority because delegated cloud auth has no env key.
func TestRelayEnrollmentIngressRequiresNoEnvironmentKey(t *testing.T) {
	r := seam.ProviderEnrollment{CommandID: "command", ExpectedRevision: 4,
		RouteTypeID: "ollama.subscription.local-relay", AccountID: "account", AccountLabel: "Account",
		AccountPurpose: "Cloud", BillingLaneID: "payer", BillingLaneLabel: "Subscription",
		RouteInstanceID: "route", RouteLabel: "Relay", CredentialSourceID: "source",
		CredentialReferenceID: "reference", BaseURL: "http://localhost:11434",
		ModelBindingID: "binding", VendorModelID: "gpt-oss:20b-cloud", BindingLabel: "Cloud model"}
	encode := func() []byte {
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	if _, err := decodeProviderEnrollment(encode()); err != nil {
		t.Fatal(err)
	}
	r.EnvironmentName = "UNRELATED_API_KEY"
	if _, err := decodeProviderEnrollment(encode()); err == nil {
		t.Fatal("relay accepted an environment key")
	}
	r.RouteTypeID = "ollama.subscription.cloud-http"
	r.EnvironmentName = ""
	if _, err := decodeProviderEnrollment(encode()); err == nil {
		t.Fatal("direct cloud accepted missing environment key")
	}
}
