package openai

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/onboardingkey"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type inventoryCredential struct {
	ref        seam.CredentialReferenceID
	generation int64
}

func (c inventoryCredential) ReferenceID() seam.CredentialReferenceID { return c.ref }
func (c inventoryCredential) Generation() int64                       { return c.generation }
func (inventoryCredential) AuthClass() seam.AuthClass                 { return seam.AuthClassAPIKey }
func (inventoryCredential) Apply(request *http.Request) error {
	request.Header.Set("Authorization", "Bearer leased-key")
	return nil
}

func TestDiscoverModelsUsesVerifyInventoryPipeAndLeasedCredential(t *testing.T) {
	var seenPath, seenAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath, seenAuth = r.URL.Path, r.Header.Get("Authorization")
		w.Header().Set("x-request-id", "req-openai-models")
		_, _ = w.Write([]byte(`{"data":[{"id":"listed-model","created":1770000000},{"id":"malformed-date","created":"unknown"}]}`))
	}))
	defer server.Close()
	adapter := &Adapter{base: server.URL, client: server.Client()}
	list, err := adapter.DiscoverModels(context.Background(), inventoryCredential{ref: "credential-a", generation: 1})
	if err != nil {
		t.Fatal(err)
	}
	if seenPath != "/v1/models" || seenAuth != "Bearer leased-key" || list.ProviderRequestID != "req-openai-models" ||
		len(list.Models) != 2 || list.Models[0].ID != "listed-model" || list.Models[0].UnavailableReason != "" ||
		list.Models[0].CreatedAt == nil || !list.Models[0].CreatedAt.Equal(time.Unix(1770000000, 0).UTC()) ||
		list.Models[0].ReleasedAt != nil || list.Models[1].CreatedAt != nil {
		t.Fatalf("unexpected enrolled OpenAI listing: path=%q auth=%q list=%+v", seenPath, seenAuth, list)
	}
}

func TestDiscoverModelsClassifiesUnauthorizedWithoutProviderBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("secret provider body"))
	}))
	defer server.Close()
	adapter := &Adapter{base: server.URL, client: server.Client()}
	_, err := adapter.DiscoverModels(context.Background(), inventoryCredential{ref: "credential-a", generation: 1})
	var classified *onboardingkey.Error
	if !errors.As(err, &classified) || classified.Cause != "credential_rejected" {
		t.Fatalf("wrong listing failure: %v", err)
	}
}
