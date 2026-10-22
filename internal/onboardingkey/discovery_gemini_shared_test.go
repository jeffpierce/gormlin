package onboardingkey

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type geminiInventoryCredential struct{}

func (geminiInventoryCredential) ReferenceID() seam.CredentialReferenceID { return "gemini-test-key" }
func (geminiInventoryCredential) Generation() int64                       { return 1 }
func (geminiInventoryCredential) AuthClass() seam.AuthClass               { return seam.AuthClassAPIKey }
func (geminiInventoryCredential) Apply(req *http.Request) error {
	req.Header.Set("x-goog-api-key", "test-key")
	return nil
}

type geminiInventoryTransport struct {
	t        *testing.T
	requests []string
}

func (transport *geminiInventoryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	transport.t.Helper()
	if req.URL.Scheme != "https" || req.URL.Host != "generativelanguage.googleapis.com" ||
		req.URL.Path != "/v1beta/models" || req.URL.Query().Get("pageSize") != "1000" ||
		req.Header.Get("x-goog-api-key") != "test-key" {
		transport.t.Errorf("wrong Gemini inventory request: %s", req.URL.String())
	}
	token := req.URL.Query().Get("pageToken")
	transport.requests = append(transport.requests, token)
	var body string
	switch token {
	case "":
		body = `{"models":[{"name":"models/first","supportedGenerationMethods":["generateContent"]}],"nextPageToken":"page+two"}`
	case "page+two":
		body = `{"models":[{"name":"models/second","supportedGenerationMethods":["generateContent"]}]}`
	default:
		return nil, fmt.Errorf("unexpected page token %q", token)
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"X-Request-Id": []string{"gemini-list-request"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}

func TestGeminiVerifyAndEnrolledInventorySharePages(t *testing.T) {
	transport := &geminiInventoryTransport{t: t}
	client := &http.Client{Transport: transport}
	verify, err := discoverModelsWithAuthReceipt(context.Background(), client, seam.APIKeyProviderGemini,
		providerOrigins[seam.APIKeyProviderGemini], func(req *http.Request) error {
			applyVerifyHeaders(req, seam.APIKeyProviderGemini, "test-key")
			return nil
		})
	if err != nil {
		t.Fatalf("Verify inventory: %v", err)
	}
	enrolled, err := ListProviderModelsWithCredential(context.Background(), client, seam.APIKeyProviderGemini,
		providerOrigins[seam.APIKeyProviderGemini], geminiInventoryCredential{})
	if err != nil {
		t.Fatalf("enrolled inventory: %v", err)
	}
	if got := fmt.Sprint(transport.requests); got != "[ page+two  page+two]" {
		t.Fatalf("both paths must read all pages with the same token: %s", got)
	}
	for name, list := range map[string]seam.ProviderModelList{"verify": verify, "enrolled": enrolled} {
		if len(list.Models) != 2 || list.Models[0].ID != "models/first" || list.Models[1].ID != "models/second" ||
			list.ProviderRequestID != "gemini-list-request" {
			t.Errorf("%s inventory lost a page or request ID: %+v", name, list)
		}
	}
}
