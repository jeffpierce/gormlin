package ollama

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type errorTestCredential struct{}

func (errorTestCredential) ReferenceID() seam.CredentialReferenceID { return "credential" }
func (errorTestCredential) Generation() int64                       { return 1 }
func (errorTestCredential) AuthClass() seam.AuthClass               { return seam.AuthClassLocalPolicy }
func (errorTestCredential) Apply(*http.Request) error               { return nil }

func TestChatHTTPErrorQualifiesOnlyExactSelectedModelNotFound(t *testing.T) {
	selected := "gormlin-probe-invalid-model-20261018-92-focus"
	for _, tc := range []struct {
		name, body string
		status     int
		wantCode   string
	}{
		{name: "exact selected model", status: http.StatusNotFound, body: fmt.Sprintf(`{"error":"model '%s' not found"}`, selected), wantCode: "model_not_found"},
		{name: "another model", status: http.StatusNotFound, body: `{"error":"model 'other' not found"}`, wantCode: "provider_rejected"},
		{name: "wrong status", status: http.StatusBadRequest, body: fmt.Sprintf(`{"error":"model '%s' not found"}`, selected), wantCode: "provider_rejected"},
		{name: "malformed body", status: http.StatusNotFound, body: `not json`},
		{name: "oversized body", status: http.StatusNotFound, body: fmt.Sprintf(`{"error":"model '%s' not found","extra":"%s"}`, selected, string(make([]byte, providerErrorLimit)))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := chatHTTPError(tc.status, strings.NewReader(tc.body), selected)
			if got.Code != tc.status || got.ProviderErrorCode != tc.wantCode {
				t.Fatalf("chatHTTPError = %#v, want status %d and code %q", got, tc.status, tc.wantCode)
			}
		})
	}
}

func TestChatHTTPErrorClassifiesAndSanitizesProviderReason(t *testing.T) {
	long := strings.Repeat("x", 400)
	for _, tc := range []struct{ name, body, wantCode, wantMessage string }{
		{"tools", `{"error":"registry.ollama.ai/library/gemma3:12b does not support tools"}`, "model_tools_unsupported", "registry.ollama.ai/library/gemma3:12b does not support tools"},
		{"thinking", `{"error":"\"m\" does not support thinking"}`, "model_thinking_unsupported", `"m" does not support thinking`},
		{"memory", `{"error":"model requires more system memory (9.0 GiB) than is available (4.0 GiB)"}`, "model_insufficient_memory", "model requires more system memory (9.0 GiB) than is available (4.0 GiB)"},
		{"control and newline", `{"error":"bad\n\u001b[31m  input\u0007"}`, "provider_rejected", "bad [31m input"},
		{"truncated", `{"error":"` + long + `"}`, "provider_rejected", long[:240]},
		{"no reason", `{"error":""}`, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := chatHTTPError(http.StatusBadRequest, strings.NewReader(tc.body), "m")
			if got.ProviderErrorCode != tc.wantCode || got.ProviderMessage != tc.wantMessage {
				t.Fatalf("chatHTTPError = %#v, want code %q message %q", got, tc.wantCode, tc.wantMessage)
			}
		})
	}
}

func TestDispatchCarriesExactModelNotFoundCauseWithoutProviderBody(t *testing.T) {
	model := "gormlin-probe-invalid-model-20261018-92-focus"
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/tags":
			_, _ = io.WriteString(w, `{"models":[{"name":"`+model+`","details":{"context_length":8192}}]}`)
		case "/api/show", "/api/ps":
			http.NotFound(w, r)
		case "/api/chat":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, fmt.Sprintf(`{"error":"model '%s' not found"}`, model))
		default:
			t.Errorf("unexpected request path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: seam.OpaqueID(localRoute),
		RouteGeneration: 1, VendorModelID: model, ExecutionMode: seam.ExecutionModeOrdinary}
	adapter, err := NewAdapter(binding, server.URL, server.Client(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	req := seam.DispatchRequest{Binding: binding, Credential: errorTestCredential{},
		Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary,
			Input: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "hello"}}}}}
	out, err := adapter.Dispatch(context.Background(), req, &ollamaTestSink{})
	var providerErr *HTTPError
	if !errors.As(err, &providerErr) || providerErr.Code != http.StatusNotFound || providerErr.ProviderErrorCode != "model_not_found" {
		t.Fatalf("Dispatch error = %v, want exact-model HTTP 404", err)
	}
	if len(out.Evidence) != 1 || out.Evidence[0].ProviderErrorCode != "model_not_found" || out.Evidence[0].ProviderStatus != "404" {
		t.Fatalf("provider evidence = %#v", out.Evidence)
	}
	cause := providerErr.DispatchCause()
	if cause.Source != "provider.ollama" || cause.Type != "model_not_found" || cause.ProviderStatus != "404" || strings.Contains(cause.Message, model) {
		t.Fatalf("provider cause is not safely bounded: %#v", cause)
	}
	if got, want := strings.Join(paths, ","), "/api/tags,/api/show,/api/chat,/api/chat"; got != want {
		t.Fatalf("paths = %s, want %s", got, want)
	}
}
