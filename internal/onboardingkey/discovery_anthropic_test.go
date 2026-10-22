package onboardingkey

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAnthropicDiscoveryPagesRetainOpenCapabilitiesAndMetadata(t *testing.T) {
	for _, provider := range []seam.APIKeyProvider{seam.APIKeyProviderAnthropic, seam.APIKeyProviderAnthropicSubscriptionToken} {
		t.Run(string(provider), func(t *testing.T) {
			var cursors []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/models" || r.Header.Get("anthropic-version") != AnthropicVersionHeader {
					t.Errorf("unexpected request path/header: %s %q", r.URL.Path, r.Header.Get("anthropic-version"))
				}
				cursors = append(cursors, r.URL.Query().Get("after_id"))
				w.Header().Set("request-id", "models-pages")
				w.Header().Set("Content-Type", "application/json")
				if len(cursors) == 1 {
					_, _ = fmt.Fprint(w, `{"data":[{"id":"future-m1","display_name":"Future M1","type":"model","line":"mythos","created_at":"2026-10-01T12:30:00Z","lifecycle":"deprecated","capabilities":{"effort":{"supported":true,"low":{"supported":true},"medium":{"supported":null},"xhigh":{"supported":false}},"thinking":{"supported":true,"types":{"adaptive":{"supported":true},"enabled":{"supported":false}}}}}],"has_more":true,"last_id":"future-m1"}`)
					return
				}
				_, _ = fmt.Fprint(w, `{"data":[{"id":"vendor-next-gen","display_name":"Next Gen","type":"model","line":null,"created_at":"bad-date","capabilities":{"effort":"malformed","thinking":{"supported":null,"types":{"future-mode":{"supported":true}}}}}],"has_more":false,"last_id":"vendor-next-gen"}`)
			}))
			defer server.Close()
			client := server.Client()
			result, err := discoverModelsWithAuthReceipt(context.Background(), client, provider, server.URL,
				func(req *http.Request) error { applyVerifyHeaders(req, provider, "opaque-key"); return nil })
			if err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(cursors) != "[ future-m1]" {
				t.Fatalf("after_id cursors = %v", cursors)
			}
			if result.ProviderRequestID != "models-pages" || len(result.Models) != 2 {
				t.Fatalf("incomplete listing: %+v", result)
			}
			first := result.Models[0]
			if first.ID != "future-m1" || first.Line != "mythos" || first.Lifecycle != "deprecated" || first.CreatedAt == nil || first.ReleasedAt != nil || first.Capabilities == nil {
				t.Fatalf("future model facts were lost: %+v", first)
			}
			effort := first.Capabilities.Effort
			if effort == nil || effort.Supported == nil || !*effort.Supported || effort.Levels["low"].Supported == nil || !*effort.Levels["low"].Supported ||
				effort.Levels["medium"].Supported != nil || effort.Levels["xhigh"].Supported == nil || *effort.Levels["xhigh"].Supported {
				t.Fatalf("effort facts were not preserved as reported: %+v", effort)
			}
			if first.Capabilities.Thinking == nil || first.Capabilities.Thinking.Types["adaptive"].Supported == nil || !*first.Capabilities.Thinking.Types["adaptive"].Supported {
				t.Fatalf("thinking facts were not retained: %+v", first.Capabilities.Thinking)
			}
			second := result.Models[1]
			if second.ID != "vendor-next-gen" || second.Line != "" || second.CreatedAt != nil || second.ReleasedAt != nil || second.Capabilities == nil ||
				second.Capabilities.Effort != nil || second.Capabilities.Thinking == nil || second.Capabilities.Thinking.Types["future-mode"].Supported == nil {
				t.Fatalf("bad optional metadata removed valid model or sibling facts: %+v", second)
			}
		})
	}
}

func TestAnthropicDiscoveryDoesNotPublishPartialPages(t *testing.T) {
	for _, laterStatus := range []int{http.StatusServiceUnavailable, http.StatusOK} {
		t.Run(fmt.Sprint(laterStatus), func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls == 1 {
					_, _ = fmt.Fprint(w, `{"data":[{"id":"first-page-model"}],"has_more":true,"last_id":"cursor-a"}`)
					return
				}
				if laterStatus != http.StatusOK {
					w.WriteHeader(laterStatus)
					return
				}
				_, _ = fmt.Fprint(w, `{"data":[{"id":"second-page-model"}],"has_more":true,"last_id":"cursor-a"}`)
			}))
			defer server.Close()
			result, err := discoverModelsWithAuthReceipt(context.Background(), server.Client(), seam.APIKeyProviderAnthropic,
				server.URL, func(req *http.Request) error {
					applyVerifyHeaders(req, seam.APIKeyProviderAnthropic, "key")
					return nil
				})
			if err == nil || len(result.Models) != 0 {
				t.Fatalf("partial pages published: result=%+v err=%v", result, err)
			}
			wantCalls := 2
			if laterStatus == http.StatusServiceUnavailable {
				wantCalls = 4
			} // page 2 plus readhttp's bounded retries
			if calls != wantCalls {
				t.Fatalf("expected later-page observation with existing retry behavior, got %d calls", calls)
			}
		})
	}
}

func TestAnthropicDiscoveryBoundsEmptyProgressingPages(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = fmt.Fprintf(w, `{"data":[],"has_more":true,"last_id":"cursor-%d"}`, calls)
	}))
	defer server.Close()
	listing, err := discoverModelsWithAuthReceipt(context.Background(), server.Client(), seam.APIKeyProviderAnthropic,
		server.URL, func(*http.Request) error { return nil })
	if err == nil || len(listing.Models) != 0 || calls != 64 {
		t.Fatalf("empty-page walk was not bounded: calls=%d err=%v models=%d", calls, err, len(listing.Models))
	}
}

// The Models API's capabilities.image_input.supported is the vision fact the
// composer and the image hydrator read as input modalities.
func TestAnthropicImageInputCapabilityIsInputModality(t *testing.T) {
	models, err := decodeAnthropic([]byte(`{"data":[
		{"id":"vision","type":"model","capabilities":{"image_input":{"supported":true}}},
		{"id":"text","type":"model","capabilities":{"image_input":{"supported":false}}},
		{"id":"unknown","type":"model","capabilities":{"image_input":{}}}],"has_more":false}`))
	if err != nil || len(models) != 3 || models[0].Capabilities == nil ||
		fmt.Sprint(models[0].Capabilities.InputModalities) != "[text image]" || models[1].Capabilities == nil ||
		fmt.Sprint(models[1].Capabilities.InputModalities) != "[text]" || models[2].Capabilities != nil {
		t.Fatalf("image_input was not read as input modalities: %+v %v", models, err)
	}
}
