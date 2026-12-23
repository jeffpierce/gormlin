package openai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const probeRequests = 6

// probeShapes are the request shapes the probe compares, named by letter.
var probeShapes = []struct {
	name          string
	topLevel, key bool
	headers       []string
}{
	{"a: top-level instructions (before)", true, false, nil},
	{"b: developer message", false, false, nil},
	{"c: b + prompt_cache_key", false, true, nil},
	{"d: c + session-id and thread-id (shipped)", false, true, []string{"session-id", "thread-id"}},
	{"e: a + session-id only", true, false, []string{"session-id"}},
	{"f: c + session-id only", false, true, []string{"session-id"}},
}

type probeVariant struct {
	name    string
	headers map[string]string
	bodies  [][]byte
}

// probeVariants builds the shapes whose letters are in only, or all of them
// when it is empty. Each has its own random tag in the tool list and the
// instructions, so no variant can read what another one wrote. Every body
// comes from the shipped encoder; the older shapes are derived from it.
func probeVariants(model, only string) ([]probeVariant, error) {
	for _, letter := range only {
		if letter < 'a' || int(letter-'a') >= len(probeShapes) {
			return nil, fmt.Errorf("no probe variant %q", letter)
		}
	}
	var variants []probeVariant
	for _, shape := range probeShapes {
		if only != "" && !strings.Contains(only, shape.name[:1]) {
			continue
		}
		tag := seam.NewOpaqueID()
		v := probeVariant{name: shape.name, headers: map[string]string{}}
		for step := range probeRequests {
			prepared, _, err := encodeRequest(probeLoopRequest(model, tag, step), func() []seam.ToolDefinition {
				return []seam.ToolDefinition{{Name: "lookup", Description: "Look up one ledger entry of set " + string(tag) + ".",
					InputSchema: json.RawMessage(`{"type":"object","properties":{"entry":{"type":"integer"}}}`)}}
			})
			if err != nil {
				return nil, err
			}
			body, err := encodeSubscriptionResponsesRequest(prepared)
			if err == nil && !shape.key {
				body, err = probeOlderShape(body, shape.topLevel)
			}
			if err != nil {
				return nil, err
			}
			v.bodies = append(v.bodies, body)
		}
		for _, header := range shape.headers {
			v.headers[header] = promptCacheKey(tag)
		}
		variants = append(variants, v)
	}
	return variants, nil
}

// probeLoopRequest is one tool loop after step results: about 1,500 tokens of
// instructions, about 1,500 in the first message (above the 1,024-token cache
// minimum without the instructions), and about 80 for each appended round.
func probeLoopRequest(model string, tag seam.OpaqueID, step int) seam.DispatchRequest {
	turns := []seam.WorkingTurn{{Role: seam.WorkingTurnUser, Content: seam.TextContent(probeText("Entry", 60) + "\nAnswer every message with the single word ok. Do not call a tool.")}}
	for n := range step {
		id := seam.OpaqueID(fmt.Sprintf("call_%d", n))
		turns = append(turns,
			seam.WorkingTurn{Sequence: uint64(2*n + 1), Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse,
				ToolCall: &seam.ToolCall{ID: id, Name: "lookup", Arguments: json.RawMessage(fmt.Sprintf(`{"entry":%d}`, n))}}}}},
			seam.WorkingTurn{Sequence: uint64(2*n + 2), Role: seam.WorkingTurnUser, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult,
				ToolResult: &seam.ToolResult{ToolCallID: id, Content: seam.TextContent(probeText("Result", 3))}}}}})
	}
	return seam.DispatchRequest{
		Binding:         seam.BindingCoordinate{RouteTypeID: SubscriptionRouteType, VendorModelID: model},
		Command:         seam.SendCommand{ConversationID: tag, Stream: true},
		AgentDefinition: &seam.StandingAgentDefinition{Instructions: "Ledger set " + string(tag) + ".\n" + probeText("Rule", 52)},
		ReasoningEffort: "low",
		WorkingTurns:    &seam.WorkingTurnSequence{Turns: turns},
	}
}

func probeText(kind string, lines int) string {
	var b strings.Builder
	for n := range lines {
		fmt.Fprintf(&b, "%s %d: the ledger keeps the amount, the date and the name of the clerk for shelf %d, in that order.\n", kind, n, n*7+3)
	}
	return b.String()
}

// probeOlderShape removes the cache key and, for the shape used before this
// change, moves the opening developer messages into top-level instructions.
func probeOlderShape(body []byte, topLevel bool) ([]byte, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, err
	}
	delete(fields, "prompt_cache_key")
	if topLevel {
		var input []json.RawMessage
		if err := json.Unmarshal(fields["input"], &input); err != nil {
			return nil, err
		}
		var opening []string
		for len(input) > 0 && developerItem(input[0]) {
			var item struct {
				Content string `json:"content"`
			}
			if err := json.Unmarshal(input[0], &item); err != nil {
				return nil, err
			}
			opening, input = append(opening, item.Content), input[1:]
		}
		fields["instructions"], _ = json.Marshal(strings.Join(opening, "\n\n"))
		fields["input"], _ = json.Marshal(input)
	}
	return json.Marshal(fields)
}

func probeEstimate(variants []probeVariant) int {
	size := 0
	for _, v := range variants {
		for _, body := range v.bodies {
			size += len(body)
		}
	}
	return size / 4
}

func probeCount(n *int64) string {
	if n == nil {
		return "none"
	}
	return strconv.FormatInt(*n, 10)
}

type probeRefusal struct {
	status  int
	failure streamFailure
}

func (r *probeRefusal) Error() string {
	return fmt.Sprintf("HTTP %d code=%s type=%s param=%s: %s", r.status, r.failure.Code, r.failure.Type, r.failure.Param, redactVendorMessage(r.failure.Message))
}

// probeSend posts one body and returns the usage of its completed response.
func probeSend(ctx context.Context, client *http.Client, token string, v probeVariant, body []byte) (*responsesUsage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.openai.com/v1/responses", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	for name, value := range v.headers {
		req.Header.Set(name, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return nil, &probeRefusal{resp.StatusCode, parseStreamFailure("probe", "http_error", raw)}
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 4096), 4<<20)
	for scanner.Scan() {
		raw, found := strings.CutPrefix(scanner.Text(), "data:")
		var event struct {
			Type     string        `json:"type"`
			Response responsesWire `json:"response"`
		}
		if !found || json.Unmarshal([]byte(raw), &event) != nil {
			continue
		}
		switch event.Type {
		case "response.completed", "response.incomplete":
			if event.Response.Usage == nil {
				return nil, fmt.Errorf("%s carried no usage", event.Type)
			}
			return event.Response.Usage, nil
		case "response.failed", "error":
			return nil, &probeRefusal{resp.StatusCode, parseStreamFailure("probe", event.Type, []byte(raw))}
		}
	}
	return nil, fmt.Errorf("stream ended without a completed response: %v", scanner.Err())
}

// The probe is checked offline: distinct shapes, each append-only, a
// known size, and headers and a token that reach the request and nothing else.
func TestSubscriptionCacheProbeShapes(t *testing.T) {
	variants, err := probeVariants("gpt-6.3-astra", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(variants) != len(probeShapes) {
		t.Fatalf("variants = %d, want %d", len(variants), len(probeShapes))
	}
	for i, v := range variants {
		shape := probeShapes[i]
		var before []json.RawMessage
		for n, body := range v.bodies {
			var wire struct {
				Instructions   string            `json:"instructions"`
				PromptCacheKey string            `json:"prompt_cache_key"`
				Input          []json.RawMessage `json:"input"`
			}
			if err := json.Unmarshal(body, &wire); err != nil {
				t.Fatal(err)
			}
			if (wire.Instructions != "") != shape.topLevel || developerItem(wire.Input[0]) == shape.topLevel || (wire.PromptCacheKey != "") != shape.key {
				t.Errorf("%s request %d has the wrong shape: %.200s", v.name, n+1, body)
			}
			for k, item := range before {
				if !bytes.Equal(item, wire.Input[k]) {
					t.Errorf("%s request %d changed item %d", v.name, n+1, k)
				}
			}
			before = wire.Input
		}
		if len(v.headers) != len(shape.headers) {
			t.Errorf("%s headers: %v", v.name, v.headers)
		}
		for _, header := range shape.headers {
			if v.headers[header] == "" {
				t.Errorf("%s has no %s", v.name, header)
			}
		}
	}
	perRequest := probeEstimate(variants) / (len(variants) * probeRequests)
	t.Logf("estimate: %d input tokens in total, %d per request", probeEstimate(variants), perRequest)
	if perRequest < 2500 || perRequest > 4500 {
		t.Errorf("estimated %d tokens per request, want about 3,000", perRequest)
	}
	picked, err := probeVariants("gpt-6.3-astra", "ef")
	if err != nil || len(picked) != 2 || picked[0].name[:1] != "e" || picked[1].name[:1] != "f" {
		t.Fatalf("picked variants: %d, %v", len(picked), err)
	}
	t.Logf("estimate for e and f: %d requests, %d input tokens", len(picked)*probeRequests, probeEstimate(picked))
	if _, err := probeVariants("gpt-6.3-astra", "eg"); err == nil {
		t.Error("an unknown variant was accepted")
	}

	const token = "fixture-token"
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("session-id") == "" || r.Header.Get("session-id") != r.Header.Get("thread-id") {
			t.Errorf("headers did not reach the request")
		}
		return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"unknown_parameter","param":"prompt_cache_key","message":"Unknown parameter."}}`))}, nil
	})}
	_, err = probeSend(context.Background(), client, token, variants[3], variants[3].bodies[0])
	if err == nil || !strings.Contains(err.Error(), "prompt_cache_key") || strings.Contains(err.Error(), token) {
		t.Errorf("refusal: %v", err)
	}
}
