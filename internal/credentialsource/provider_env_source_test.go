package credentialsource

import (
	"context"
	"errors"
	"net/http"
	"os"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// dummyProviderSecret is a placeholder value. These tests never read or require
// a real provider credential from the developer's environment.
const dummyProviderSecret = "dummy-not-a-real-credential"

func envSourceRecord(kind, envName string) credentialauthority.SourceRecord {
	return credentialauthority.SourceRecord{SourceID: "source-" + kind, AccountID: "account-" + kind, Kind: kind,
		Ownership: credentialauthority.OwnershipVendorObserver, Revision: 1, Enabled: true,
		Locator: credentialauthority.Locator{Kind: "environment", EnvName: envName}}
}

func observationCause(t *testing.T, err error) string {
	t.Helper()
	var typed seam.TypedError
	if !errors.As(err, &typed) {
		t.Fatalf("observation error was not typed: %v", err)
	}
	if typed.Code != seam.CodeCredentialUnavailable {
		t.Fatalf("observation code %q, want %q", typed.Code, seam.CodeCredentialUnavailable)
	}
	return typed.UnderlyingCause.Type
}

func TestExplicitEnvProviderObserversReadOnlyTheNamedVariable(t *testing.T) {
	cases := []struct {
		name, variable string
		adapter        credentialauthority.SourceAdapter
		kind           string
		authClass      seam.AuthClass
		method, url    string
		wantHeader     [][2]string
		absentHeader   []string
	}{
		{name: "anthropic metered API key", variable: "GORMLIN_TEST_ANTHROPIC_API_KEY",
			adapter: &AnthropicAPIKeyObserver{}, kind: AnthropicAPIKeySource, authClass: seam.AuthClassAPIKey,
			method: http.MethodPost, url: "https://api.anthropic.com/v1/messages",
			wantHeader:   [][2]string{{"x-api-key", dummyProviderSecret}, {"anthropic-version", "2023-06-01"}},
			absentHeader: []string{"Authorization", "anthropic-beta"}},
		{name: "openai metered API key", variable: "GORMLIN_TEST_OPENAI_API_KEY",
			adapter: &OpenAIAPIKeyObserver{}, kind: OpenAIAPIKeySource, authClass: seam.AuthClassAPIKey,
			method: http.MethodPost, url: "https://api.openai.com/v1/chat/completions",
			wantHeader:   [][2]string{{"Authorization", "Bearer " + dummyProviderSecret}},
			absentHeader: []string{"x-api-key"}},
		{name: "claude subscription token", variable: "GORMLIN_TEST_CLAUDE_CODE_OAUTH_TOKEN",
			adapter: &AnthropicEnvTokenObserver{}, kind: AnthropicSubscriptionTokenSource, authClass: seam.AuthClassSubscriptionOAuth,
			method: http.MethodPost, url: "https://api.anthropic.com/v1/messages",
			wantHeader:   [][2]string{{"Authorization", "Bearer " + dummyProviderSecret}, {"anthropic-beta", "oauth-2025-04-20"}},
			absentHeader: []string{"x-api-key"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.adapter.Kind() != tc.kind {
				t.Fatalf("adapter kind %q, want %q", tc.adapter.Kind(), tc.kind)
			}
			t.Setenv(tc.variable, dummyProviderSecret)
			observed, err := tc.adapter.Resolve(context.Background(), envSourceRecord(tc.kind, tc.variable))
			if err != nil {
				t.Fatalf("resolve: %v", err)
			}
			if observed.Outcome != seam.CredentialResolved || observed.EffectiveAuthClass != tc.authClass ||
				observed.Handle == nil || observed.Handle.AuthClass() != tc.authClass {
				t.Fatalf("observation did not qualify the expected lane: %+v", observed)
			}
			if observed.ExpiresAt != nil {
				t.Fatalf("an environment source claimed an expiry it cannot observe: %v", observed.ExpiresAt)
			}
			if !observed.StableIdentity || observed.MutationOwner != credentialauthority.OwnershipVendorObserver {
				t.Fatalf("observation lacked bounded observer-lane identity evidence: %+v", observed)
			}
			handle, ok := observed.Handle.(seam.HTTPCredentialHandle)
			if !ok {
				t.Fatalf("handle is not an HTTP credential handle")
			}
			request, err := http.NewRequest(tc.method, tc.url, nil)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			if err := handle.Apply(request); err != nil {
				t.Fatalf("apply: %v", err)
			}
			for _, pair := range tc.wantHeader {
				if got := request.Header.Get(pair[0]); got != pair[1] {
					t.Fatalf("header %s was not presented as the route requires", pair[0])
				}
			}
			for _, name := range tc.absentHeader {
				if request.Header.Get(name) != "" {
					t.Fatalf("header %s must not be set by this source", name)
				}
			}
			unqualified, err := http.NewRequest(http.MethodGet, "https://example.invalid/v1/messages", nil)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			if err := handle.Apply(unqualified); err == nil {
				t.Fatalf("handle applied credentials to an unqualified target")
			}
		})
	}
}

func TestExplicitEnvProviderObserversHoldWithoutTheVariable(t *testing.T) {
	const variable = "GORMLIN_TEST_VARIABLE_THAT_IS_NOT_SET"
	// Seed then clear only this test-specific name, so ambient state cannot
	// turn the missing-value case into a credential read.
	t.Setenv(variable, dummyProviderSecret)
	if err := os.Unsetenv(variable); err != nil {
		t.Fatal(err)
	}
	adapters := []credentialauthority.SourceAdapter{
		&AnthropicAPIKeyObserver{}, &OpenAIAPIKeyObserver{}, &AnthropicEnvTokenObserver{},
	}
	for _, adapter := range adapters {
		absent := envSourceRecord(adapter.Kind(), variable)
		if _, err := adapter.Resolve(context.Background(), absent); observationCause(t, err) != "credential_unavailable" {
			t.Fatalf("%s reported %q for an unset variable, want credential_unavailable", adapter.Kind(), observationCause(t, err))
		}
		fileLocator := absent
		fileLocator.Locator = credentialauthority.Locator{Kind: "file", Path: "/tmp/credentials.json"}
		if _, err := adapter.Resolve(context.Background(), fileLocator); observationCause(t, err) != "explicit_observer_source_required" {
			t.Fatalf("%s accepted a non-environment locator", adapter.Kind())
		}
		wrongKind := envSourceRecord("some.other.kind.v1", "GORMLIN_TEST_ANY_VARIABLE")
		if _, err := adapter.Resolve(context.Background(), wrongKind); observationCause(t, err) != "explicit_observer_source_required" {
			t.Fatalf("%s observed a source record belonging to another kind", adapter.Kind())
		}
	}
}

func TestProviderEnvObserversRejectEmptyAndWhitespaceValues(t *testing.T) {
	const variable = "GORMLIN_TEST_EMPTY_PROVIDER_KEY"
	adapters := []credentialauthority.SourceAdapter{&AnthropicAPIKeyObserver{}, &OpenAIAPIKeyObserver{}}
	for _, value := range []string{"", "   "} {
		t.Run(map[string]string{"": "empty", "   ": "whitespace"}[value], func(t *testing.T) {
			t.Setenv(variable, value)
			for _, adapter := range adapters {
				if _, err := adapter.Resolve(context.Background(), envSourceRecord(adapter.Kind(), variable)); observationCause(t, err) != "credential_unavailable" {
					t.Fatalf("%s accepted an unusable named value", adapter.Kind())
				}
			}
		})
	}
}

func TestProviderEnvObserverHandleReadsRotatedValueAtUse(t *testing.T) {
	const variable = "GORMLIN_TEST_ROTATING_OPENAI_KEY"
	t.Setenv(variable, "dummy-first-test-value")
	observed, err := (&OpenAIAPIKeyObserver{}).Resolve(context.Background(), envSourceRecord(OpenAIAPIKeySource, variable))
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(observed.PrivateFingerprintInput) != 0 || observed.MutationOwner != credentialauthority.OwnershipVendorObserver ||
		observed.EffectiveAuthClass != seam.AuthClassAPIKey {
		t.Fatal("environment qualification retained material or changed the selected observer lane")
	}
	handle, ok := observed.Handle.(seam.HTTPCredentialHandle)
	if !ok {
		t.Fatal("observation did not return an HTTP credential handle")
	}
	t.Setenv(variable, "dummy-rotated-test-value")
	request, err := http.NewRequest(http.MethodPost, "https://api.openai.com/v1/chat/completions", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := handle.Apply(request); err != nil {
		t.Fatalf("apply after rotation: %v", err)
	}
	if got := request.Header.Get("Authorization"); got != "Bearer dummy-rotated-test-value" {
		t.Fatal("per-call environment lookup did not use the current selected value")
	}
}

func TestOpenAIAPIKeyAppliesToResponsesOnTheSelectedOrigin(t *testing.T) {
	handle := &providerHTTPHandle{provider: providerOpenAIAPI, authClass: seam.AuthClassAPIKey, token: dummyProviderSecret}
	request, err := http.NewRequest(http.MethodPost, "https://api.openai.com/v1/responses", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := handle.Apply(request); err != nil {
		t.Fatalf("Responses request refused before dispatch: %v", err)
	}
	if request.Header.Get("Authorization") != "Bearer "+dummyProviderSecret {
		t.Fatal("Responses request did not receive the selected key")
	}
	other, err := http.NewRequest(http.MethodPost, "https://example.invalid/v1/responses", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := handle.Apply(other); err == nil {
		t.Fatal("selected key attached outside the OpenAI origin")
	}
}
