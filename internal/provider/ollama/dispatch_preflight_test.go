package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type relayTestCredential struct{}

func (relayTestCredential) ReferenceID() seam.CredentialReferenceID { return "credential" }
func (relayTestCredential) Generation() int64                       { return 1 }
func (relayTestCredential) AuthClass() seam.AuthClass               { return seam.AuthClassDelegatedAccount }
func (relayTestCredential) Apply(*http.Request) error               { return nil }

type localTestCredential struct{}

func (localTestCredential) ReferenceID() seam.CredentialReferenceID { return "credential" }
func (localTestCredential) Generation() int64                       { return 1 }
func (localTestCredential) AuthClass() seam.AuthClass               { return seam.AuthClassLocalPolicy }
func (localTestCredential) Apply(*http.Request) error               { return nil }

func TestMissingInventoryAndShowAreAdvisoryUntilExactChatRequest(t *testing.T) {
	for _, tc := range []struct {
		name, route, model string
		credential         seam.CredentialHandle
		status             bool
		tagsBody           string
		showBody           string
	}{
		{name: "local suffix is not route evidence", route: localRoute, model: "model-cloud", credential: localTestCredential{},
			tagsBody: `{"models":[{"name":"model-cloud","details":{"context_length":8192}}]}`},
		{name: "relay absent inventory is not local evidence", route: relayRoute, model: "chosen-cloud-model", credential: relayTestCredential{}, status: true},
		{name: "exact Ollama Cloud inventory with show omission still dispatches", route: relayRoute, model: "gpt-oss:20b-cloud", credential: relayTestCredential{}, status: true,
			tagsBody: `{"models":[{"name":"gpt-oss:20b-cloud","model":"gpt-oss:20b-cloud","remote_model":"gpt-oss:20b","remote_host":"https://ollama.com"}]}`,
			showBody: `{"details":{"family":"gptoss"},"capabilities":["completion"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var paths []string
			var chatModel string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/status":
					if tc.status {
						_, _ = io.WriteString(w, `{"cloud":{"disabled":false}}`)
					} else {
						http.NotFound(w, r)
					}
				case "/api/tags":
					if tc.tagsBody == "" {
						http.NotFound(w, r)
					} else {
						_, _ = io.WriteString(w, tc.tagsBody)
					}
				case "/api/show":
					if tc.showBody == "" {
						http.NotFound(w, r)
					} else {
						_, _ = io.WriteString(w, tc.showBody)
					}
				case "/api/chat":
					var body struct {
						Model string `json:"model"`
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("decode chat request: %v", err)
					}
					chatModel = body.Model
					http.NotFound(w, r)
				case "/api/pull":
					t.Errorf("unexpected model pull")
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: seam.OpaqueID(tc.route),
				RouteGeneration: 1, VendorModelID: tc.model, ExecutionMode: seam.ExecutionModeOrdinary}
			adapter, err := NewAdapter(binding, server.URL, server.Client(), nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			req := seam.DispatchRequest{Binding: binding, Credential: tc.credential,
				Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary,
					Input: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "hello"}}}}}
			_, err = adapter.Dispatch(context.Background(), req, &ollamaTestSink{})
			var providerErr *HTTPError
			if !errors.As(err, &providerErr) || providerErr.Code != http.StatusNotFound {
				t.Fatalf("Dispatch error = %v, want provider HTTP 404", err)
			}
			if chatModel != tc.model {
				t.Fatalf("chat model = %q, want exact selection %q", chatModel, tc.model)
			}
			// The local route loads the model (an empty-messages /api/chat) and
			// reads its runner's context before sending; here the load is refused.
			want := []string{"/api/tags", "/api/show", "/api/chat", "/api/chat"}
			if tc.status {
				want = []string{"/api/status", "/api/tags", "/api/show", "/api/chat"}
			}
			if !reflect.DeepEqual(paths, want) {
				t.Fatalf("request paths = %#v, want %#v", paths, want)
			}
		})
	}
}

func TestExplicitRelayStatusAndPositiveDestinationRemainRouteFailures(t *testing.T) {
	for _, tc := range []struct {
		name, route                                          string
		credential                                           seam.CredentialHandle
		statusBody, tagsBody, showBody, modelfile, wantError string
		wantPaths                                            []string
	}{
		{name: "explicit cloud disabled", route: relayRoute, credential: relayTestCredential{},
			statusBody: `{"cloud":{"disabled":true}}`, wantError: "ollama: relay_cloud_disabled", wantPaths: []string{"/api/status"}},
		{name: "positive relay destination mismatch", route: relayRoute, credential: relayTestCredential{},
			statusBody: `{"cloud":{"disabled":false}}`, tagsBody: `{"models":[{"name":"chosen","model":"chosen","remote_host":"http://other.invalid"}]}`,
			wantError: "ollama: relay_model_destination_mismatch", wantPaths: []string{"/api/status", "/api/tags"}},
		{name: "positive local remote metadata", route: localRoute, credential: localTestCredential{},
			tagsBody:  `{"models":[{"name":"chosen","model":"chosen","remote_model":"remote"}]}`,
			wantError: "ollama: remote_model_prohibited_on_local_route", wantPaths: []string{"/api/tags"}},
		{name: "positive local blob source on relay", route: relayRoute, credential: relayTestCredential{},
			statusBody: `{"cloud":{"disabled":false}}`, tagsBody: `{"models":[]}`,
			modelfile: "FROM /home/ollama/.ollama/models/blobs/sha256:" + strings.Repeat("a", 64),
			wantError: "ollama: relay_local_model_confirmed", wantPaths: []string{"/api/status", "/api/tags", "/api/show"}},
		{name: "positive Windows local blob source on relay", route: relayRoute, credential: relayTestCredential{},
			statusBody: `{"cloud":{"disabled":false}}`, tagsBody: `{"models":[]}`,
			modelfile: `FROM C:\Users\ollama\.ollama\models\blobs\sha256-` + strings.Repeat("b", 64),
			wantError: "ollama: relay_local_model_confirmed", wantPaths: []string{"/api/status", "/api/tags", "/api/show"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var paths []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/status":
					_, _ = io.WriteString(w, tc.statusBody)
				case "/api/tags":
					_, _ = io.WriteString(w, tc.tagsBody)
				case "/api/show":
					if tc.modelfile != "" {
						_ = json.NewEncoder(w).Encode(map[string]any{"modelfile": tc.modelfile, "capabilities": []string{"completion"}})
					} else {
						_, _ = io.WriteString(w, tc.showBody)
					}
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: seam.OpaqueID(tc.route),
				RouteGeneration: 1, VendorModelID: "chosen", ExecutionMode: seam.ExecutionModeOrdinary}
			adapter, err := NewAdapter(binding, server.URL, server.Client(), nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			req := seam.DispatchRequest{Binding: binding, Credential: tc.credential,
				Command: seam.SendCommand{ModelBindingID: binding.ModelBindingID, ExecutionMode: seam.ExecutionModeOrdinary,
					Input: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "hello"}}}}}
			_, err = adapter.Dispatch(context.Background(), req, &ollamaTestSink{})
			if err == nil || err.Error() != tc.wantError {
				t.Fatalf("Dispatch error = %v, want %q", err, tc.wantError)
			}
			if !reflect.DeepEqual(paths, tc.wantPaths) {
				t.Fatalf("request paths = %#v, want %#v", paths, tc.wantPaths)
			}
		})
	}
}

func TestLocalBlobSourceRequiresExactDigestLeaf(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		want         bool
	}{
		{name: "POSIX digest", source: "/models/blobs/sha256:" + strings.Repeat("a", 64), want: true},
		{name: "Windows digest", source: `C:\models\blobs\sha256-` + strings.Repeat("b", 64), want: true},
		{name: "short digest is unknown", source: "/models/blobs/sha256:abc"},
		{name: "nonhex digest is unknown", source: "/models/blobs/sha256:" + strings.Repeat("g", 64)},
		{name: "relative path is unknown", source: "models/blobs/sha256:" + strings.Repeat("a", 64)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := localBlobSource("FROM " + tc.source); got != tc.want {
				t.Fatalf("localBlobSource() = %v, want %v", got, tc.want)
			}
		})
	}
}
