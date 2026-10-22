package anthropic

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/onboardingkey"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type discoveryCredential struct {
	ref        seam.CredentialReferenceID
	generation int64
	token      string
}

func TestDiscoverModelsNamesUnauthorizedAsCredentialRejectedWithoutBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("sensitive provider response body"))
	}))
	defer server.Close()
	adapter := NewAdapterAtBase("binding-a", server.Client(), server.URL, nil, nil, nil)
	_, err := adapter.DiscoverModels(context.Background(), discoveryCredential{ref: "credential-a", generation: 12, token: "opaque-test-token"})
	var typed *onboardingkey.Error
	if !errors.As(err, &typed) || typed.Cause != "credential_rejected" || strings.Contains(err.Error(), "sensitive") {
		t.Fatalf("unauthorized listing failure was not safely classified: %v", err)
	}
}

func (c discoveryCredential) ReferenceID() seam.CredentialReferenceID { return c.ref }
func (c discoveryCredential) Generation() int64                       { return c.generation }
func (discoveryCredential) AuthClass() seam.AuthClass                 { return seam.AuthClassSubscriptionOAuth }
func (c discoveryCredential) Apply(request *http.Request) error {
	request.Header.Set("Authorization", "Bearer "+c.token)
	return nil
}

func TestDiscoverModelsUsesThePassedAccountLeaseOnConfiguredRoute(t *testing.T) {
	var seenAuth, seenPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth, seenPath = r.Header.Get("Authorization"), r.URL.Path
		w.Header().Set("request-id", "req-account-a")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"claude-account-model","display_name":"Account Model","type":"model"}]}`))
	}))
	defer server.Close()
	adapter := NewAdapterAtBase("binding-a", server.Client(), server.URL, nil, nil, nil)
	credential := discoveryCredential{ref: "credential-a", generation: 12, token: "opaque-test-token"}
	result, err := adapter.DiscoverModels(context.Background(), credential)
	if err != nil {
		t.Fatal(err)
	}
	if seenAuth != "Bearer opaque-test-token" || seenPath != "/v1/models" {
		t.Fatalf("request escaped its passed credential/route: auth=%q path=%q", seenAuth, seenPath)
	}
	if result.ProviderRequestID != "req-account-a" || len(result.Models) != 1 || result.Models[0].ID != "claude-account-model" {
		t.Fatalf("unexpected account inventory: %+v", result)
	}
}
