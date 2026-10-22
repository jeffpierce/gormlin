package gemini

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Verify and an enrolled route both call this operation. A second page must
// use the same credential application and cannot disappear from onboarding.
func TestDiscoverModelsWithHTTPReadsEveryPageWithCredential(t *testing.T) {
	var pages, credentials int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pages++
		if r.Header.Get("x-goog-api-key") != "test-key" {
			t.Errorf("page %d missing its credential", pages)
		}
		if r.URL.Path != "/v1beta/models" || r.URL.Query().Get("pageSize") != "1000" {
			t.Errorf("page %d used unexpected inventory request: %s", pages, r.URL.String())
		}
		w.Header().Set("x-request-id", "inventory-request")
		switch pages {
		case 1:
			if r.URL.Query().Has("pageToken") {
				t.Errorf("first page unexpectedly had a page token")
			}
			fmt.Fprint(w, `{"models":[{"name":"models/first","supportedGenerationMethods":["generateContent"]}],"nextPageToken":"next+page"}`)
		case 2:
			if r.URL.Query().Get("pageToken") != "next+page" {
				t.Errorf("second page lost its exact token: %s", r.URL.String())
			}
			fmt.Fprint(w, `{"models":[{"name":"models/second","supportedGenerationMethods":["generateContent"]}]}`)
		default:
			t.Errorf("unexpected third inventory page")
		}
	}))
	defer server.Close()

	list, err := DiscoverModelsWithHTTP(context.Background(), server.Client(), server.URL, func(r *http.Request) error {
		credentials++
		r.Header.Set("x-goog-api-key", "test-key")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if pages != 2 || credentials != 2 || len(list.Models) != 2 || list.Models[0].ID != "models/first" || list.Models[1].ID != "models/second" || list.ProviderRequestID != "inventory-request" {
		t.Fatalf("inventory pages were not joined: pages=%d credential_calls=%d list=%+v", pages, credentials, list)
	}
}
