// ported from gormlin-app internal/mcp/server/server_fakes_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: the quarry's fakeTool implemented its Tool interface
// (Name/Description/Schema/Execute); W's served set is a *tools.Registry of
// definitions plus handlers, so the fake is a definition-and-handler pair
// registered into a registry. Every other ported test in this package drives
// the face through these helpers, as they did through fakeTool.
// divergences: none.
package toolface

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// testFaceLabel is the identity every fake face in this package presents.
const testFaceLabel = "test-face"

// fakeFamily is one registrable family: its definition and its handler.
type fakeFamily struct {
	name        string
	description string
	schema      string
	run         func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error)
}

func (f fakeFamily) definition() tools.ToolDefinition {
	schema := f.schema
	if schema == "" {
		schema = `{"type":"object"}`
	}
	description := f.description
	if description == "" {
		description = "fake family for tests"
	}
	return tools.ToolDefinition{Name: f.name, Description: description, InputSchema: json.RawMessage(schema)}
}

func (f fakeFamily) handler() tools.RichHandler {
	if f.run != nil {
		return f.run
	}
	return func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
		return tools.TextResult("ok"), nil
	}
}

// faceRegistry builds a registry holding exactly these families, the way
// MountFamilies builds one from a face's configured list.
func faceRegistry(families ...fakeFamily) *tools.Registry {
	registry := tools.NewRegistry()
	for _, family := range families {
		registry.RegisterRich(family.definition(), family.handler())
	}
	return registry
}

// faceNames returns the family names mounted by a test face.
func faceNames(families ...fakeFamily) []string {
	names := make([]string, 0, len(families))
	for _, family := range families {
		names = append(names, family.name)
	}
	return names
}

// newTestServer builds a face serving exactly these registered families.
func newTestServer(families ...fakeFamily) *Server {
	face := seam.FaceConfig{Enabled: true, Label: testFaceLabel, Families: faceNames(families...)}
	return New(Options{
		Name:               "gormlin-palace",
		Version:            "test",
		Label:              face.Identity(),
		Registry:           faceRegistry(families...),
		Policy:             NewPolicy(face, face.Families),
		ReadPermissionTier: fullPermissionTierReader(), RoleTools: testRoleTools,
		Families: face.Families,
	})
}

func fullPermissionTierReader() PermissionTierReader {
	return func(context.Context) (seam.ResolvedPermissionTier, error) {
		return seam.ResolvedPermissionTier{
			Tier: seam.PermissionTierFull, Source: seam.PermissionTierSourceAdminDefault,
			ConfigRevision: seam.ConfigRevisionInt(1),
		}, nil
	}
}

// notifyFamily is the echo family the quarry's testServer registered.
var notifyFamily = fakeFamily{
	name: "notify",
	run: func(_ context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		var args struct {
			Msg string `json:"msg"`
		}
		_ = json.Unmarshal(call.Arguments, &args)
		return tools.TextResult("echo:" + args.Msg), nil
	},
}

func testServer() *Server { return newTestServer(notifyFamily) }

// handle runs one raw message through HandleMessage.
func handle(t *testing.T, s *Server, raw string) *rpcResponse {
	t.Helper()
	return s.HandleMessage(context.Background(), []byte(raw))
}

// decodeResult unmarshals a response's Result into dst via a JSON round trip
// (Result is `any` holding concrete structs).
func decodeResult(t *testing.T, resp *rpcResponse, dst any) {
	t.Helper()
	if resp == nil {
		t.Fatal("expected a response, got nil")
	}
	if resp.Error != nil {
		t.Fatalf("expected result, got error %d: %s", resp.Error.Code, resp.Error.Message)
	}
	data, err := json.Marshal(resp.Result)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
}

func callResult(t *testing.T, resp *rpcResponse) ToolsCallResult {
	t.Helper()
	var result ToolsCallResult
	decodeResult(t, resp, &result)
	return result
}

func post(t *testing.T, ts *httptest.Server, body string, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// testRole is the role every test face names; testRoleTools admits all of it.
const testRole = "agent:prime:main"

func testRoleTools(_ context.Context, role string, _ *tools.Registry) (*tools.AdmittedTools, error) {
	return tools.AdmitEverything(role), nil
}

// serve is httptest.NewServer for a face handler, with the face told the
// address it is bound to so the Host gate has something to compare against.
func serve(s *Server) *httptest.Server {
	ts := httptest.NewServer(s.HTTPHandler())
	s.setBound(ts.Listener.Addr().String())
	return ts
}
