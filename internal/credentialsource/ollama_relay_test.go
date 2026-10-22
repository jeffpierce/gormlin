package credentialsource

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestOllamaLocalAccountObserverAcceptsDaemonStatusWire(t *testing.T) {
	var accountID = "account-a"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/status":
			if r.Method != http.MethodGet {
				t.Errorf("status method = %s", r.Method)
			}
			_, _ = io.WriteString(w, `{"cloud":{"disabled":false}}`)
		case "/api/me":
			if r.Method != http.MethodPost {
				t.Errorf("me method = %s", r.Method)
			}
			body, _ := io.ReadAll(r.Body)
			if string(body) != "{}" {
				t.Errorf("me body = %q", body)
			}
			_, _ = io.WriteString(w, `{"id":"`+accountID+`","email":"hidden@example.invalid","name":"hidden","plan":"pro"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	observer := &OllamaLocalAccountObserver{}
	observed, err := observer.Resolve(context.Background(), credentialauthority.SourceRecord{
		SourceID: "source-a", AccountID: "account-a", Kind: OllamaLocalAccountSource,
		Ownership: credentialauthority.OwnershipVendorObserver, Revision: 1, Enabled: true,
		Locator: credentialauthority.Locator{Kind: "endpoint", Path: server.URL},
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if string(observed.EffectiveAuthClass) != "delegated-account" || observed.Subject == nil || !observed.StableIdentity {
		t.Fatalf("unexpected observed credential metadata: auth=%q subject=%v stable=%v", observed.EffectiveAuthClass, observed.Subject != nil, observed.StableIdentity)
	}

	request := httptest.NewRequest(http.MethodGet, server.URL+"/api/tags", nil)
	request.Header.Set("Authorization", "Bearer should-be-removed")
	if err := observed.Handle.(seam.HTTPCredentialHandle).Apply(request); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if request.Header.Get("Authorization") != "" {
		t.Fatal("Apply() retained authorization header")
	}
}

func TestOllamaRelayHandleRejectsCapturedSubjectChange(t *testing.T) {
	accountID := "account-a"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/status" {
			_, _ = io.WriteString(w, `{"cloud":{"disabled":false}}`)
			return
		}
		if r.URL.Path == "/api/me" {
			_, _ = io.WriteString(w, `{"id":"`+accountID+`"}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	observer := &OllamaLocalAccountObserver{}
	observed, err := observer.Resolve(context.Background(), credentialauthority.SourceRecord{
		SourceID: "source-a", AccountID: "account-a", Kind: OllamaLocalAccountSource,
		Ownership: credentialauthority.OwnershipVendorObserver, Revision: 1, Enabled: true,
		Locator: credentialauthority.Locator{Kind: "endpoint", Path: server.URL},
	})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	accountID = "account-b"
	request := httptest.NewRequest(http.MethodPost, server.URL+"/api/chat", strings.NewReader(`{}`))
	request.Header.Set("Authorization", "Bearer should-remain-on-failure")
	err = observed.Handle.(seam.HTTPCredentialHandle).Apply(request)
	if err == nil || !strings.Contains(err.Error(), "credential") {
		t.Fatalf("Apply() error = %v, want credential failure", err)
	}
	if request.Header.Get("Authorization") == "" {
		t.Fatal("Apply() cleared headers before subject mismatch was rejected")
	}
}
