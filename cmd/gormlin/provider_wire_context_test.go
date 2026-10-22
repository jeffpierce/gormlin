package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAnthropicCodecFinalWireReportsExactHostPoliciesWithoutBodies(t *testing.T) {
	var captured bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&captured, &slog.HandlerOptions{Level: slog.LevelDebug}))
	codec := anthropicRequestCodec{maxTokens: 512, logger: log}
	req := seam.DispatchRequest{
		Command:                 seam.SendCommand{Envelope: seam.Envelope{OperationID: "goal-operation", TraceID: "goal-trace"}, Input: seam.TextContent("PRIVATE_MESSAGE_SENTINEL")},
		Binding:                 seam.BindingCoordinate{VendorModelID: "claude-haiku-5-5"},
		GoalInstructions:        "PRIVATE_GOAL_SENTINEL recorded operator resume",
		SourceTrustInstructions: provider.InboxSourceTrustInstructions(),
	}
	body, err := codec.EncodeBody(req)
	if err != nil {
		t.Fatal(err)
	}
	var receipt map[string]any
	for _, line := range strings.Split(captured.String(), "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == "anthropic final wire host context" {
			receipt = record
		}
	}
	if receipt == nil || receipt["goal_policy_in_system"] != true || receipt["source_policy_in_system"] != true || receipt["host_context_exact_system_block"] != true {
		t.Fatalf("serialized-system authority observation missing: %+v", receipt)
	}
	if receipt["wire_body_sha256"] != wireContextDigest(body) || receipt["goal_policy_sha256"] != wireContextDigest([]byte(req.GoalInstructions)) || receipt["goal_policy_bytes"] != float64(len(req.GoalInstructions)) {
		t.Fatal("wire receipt does not match exact returned JSON and accepted policy")
	}
	for _, secret := range []string{"PRIVATE_MESSAGE_SENTINEL", "PRIVATE_GOAL_SENTINEL", req.SourceTrustInstructions} {
		if strings.Contains(captured.String(), secret) {
			t.Fatal("body-free diagnostic emitted content")
		}
	}
}

func TestAnthropicWireContextDoesNotCountGoalTextInUserMessagesAsSystem(t *testing.T) {
	req := seam.DispatchRequest{GoalInstructions: "goal-authority"}
	body := []byte(`{"system":[{"type":"text","text":"other-system"}],"messages":[{"role":"user","content":"goal-authority"}]}`)
	facts := inspectAnthropicWireContext(req, body)
	if facts.DecodeStatus != "observed" || facts.GoalPolicyInSystem || facts.HostExactSystemBlock {
		t.Fatalf("user content mistaken for system authority: %+v", facts)
	}
	for _, fixture := range []struct{ body, status string }{
		{`{`, "invalid_json"}, {`{}`, "system_absent"}, {`{"system":42}`, "system_shape_invalid"},
	} {
		if got := inspectAnthropicWireContext(req, []byte(fixture.body)); got.DecodeStatus != fixture.status || got.GoalPolicyInSystem {
			t.Fatalf("bad wire shape reported as goal policy: %+v", got)
		}
	}
}

type wireModuleSelection struct {
	slog.Handler
	selected bool
}

func (h wireModuleSelection) ModuleEnabled(module string, level slog.Level) bool {
	return h.selected && module == "provider.anthropic" && level == slog.LevelDebug
}

func TestAnthropicWireDiagnosticUsesLiveModuleSelection(t *testing.T) {
	var output bytes.Buffer
	base := slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug})
	logAnthropicFinalWireContext(slog.New(wireModuleSelection{Handler: base}), seam.DispatchRequest{}, []byte(`{`))
	if output.Len() != 0 {
		t.Fatal("unselected provider debug constructed a wire receipt")
	}
	logAnthropicFinalWireContext(slog.New(wireModuleSelection{Handler: base, selected: true}), seam.DispatchRequest{}, []byte(`{}`))
	if !strings.Contains(output.String(), "system_absent") {
		t.Fatal("selected provider debug did not report actual wire shape")
	}
}

func TestAnthropicCodecManifestShowsStablePrefixThenAppendedToolLoopContent(t *testing.T) {
	codec := anthropicRequestCodec{maxTokens: 512}
	request := seam.DispatchRequest{
		Command:  seam.SendCommand{Envelope: seam.Envelope{OperationID: "manifest-operation"}, Input: seam.TextContent("question")},
		Binding:  seam.BindingCoordinate{VendorModelID: "claude-opus-5-5"},
		Keyframe: "[Gormlin harness keyframe] fixed for this accepted user turn",
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser,
			Content: seam.TextContent("question")}}},
	}
	firstBody, err := codec.EncodeBody(request)
	if err != nil {
		t.Fatal(err)
	}
	first := anthropicRequestSections(firstBody)
	if got := observeWireManifest("manifest-operation", firstBody, first); got.ChangeKind != "baseline" {
		t.Fatalf("first request did not establish a baseline: %+v", got)
	}
	request.WorkingTurns = &seam.WorkingTurnSequence{Revision: 2, Turns: []seam.WorkingTurn{
		{Sequence: 0, Role: seam.WorkingTurnUser, Content: seam.TextContent("question")},
		{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("tool call")},
		{Sequence: 2, Role: seam.WorkingTurnUser, Content: seam.TextContent("tool result")},
	}}
	secondBody, err := codec.EncodeBody(request)
	if err != nil {
		t.Fatal(err)
	}
	second := observeWireManifest("manifest-operation", secondBody, anthropicRequestSections(secondBody))
	if second.ChangeKind != "appended" || second.FirstChange != "messages[1].assistant[0]" {
		t.Fatalf("tool-loop request did not preserve its prior wire prefix: %+v", second)
	}
	if len(first) == 0 || len(second.Sections) <= len(first) || !sameWireContent(first[0], second.Sections[0]) ||
		second.BodySHA256 != wireContextDigest(secondBody) {
		t.Fatalf("static request sections changed or new sections were not appended: first=%+v second=%+v", first, second.Sections)
	}
	for _, section := range second.Sections {
		if section.Name == "messages[0].user[1]" && section.CachePoint {
			t.Fatal("dynamic host keyframe unexpectedly became a cache breakpoint")
		}
	}
	request.Keyframe = "[Gormlin harness keyframe] refreshed clock must be detected"
	mutatedBody, err := codec.EncodeBody(request)
	if err != nil {
		t.Fatal(err)
	}
	mutated := observeWireManifest("manifest-operation", mutatedBody, anthropicRequestSections(mutatedBody))
	if mutated.ChangeKind != "prefix_changed" || mutated.FirstChange != "messages[0].user[1]" {
		t.Fatalf("manifest failed to locate a rewritten sent keyframe: %+v", mutated)
	}
}

func TestAnthropicManifestRetainsSentFrameAcrossUserTurnBoundary(t *testing.T) {
	codec := anthropicRequestCodec{maxTokens: 512}
	call := seam.ToolCall{ID: "lookup-1", Name: "lookup", Arguments: json.RawMessage(`{"q":"first"}`)}
	result := seam.ToolResult{ToolCallID: call.ID, Content: seam.TextContent("first result")}
	toolUse := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &call}}}
	toolResult := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult, ToolResult: &result}}}
	firstFrame := "[Gormlin harness keyframe] first user turn"
	first := seam.DispatchRequest{Command: seam.SendCommand{Input: seam.TextContent("first accepted input")},
		Binding: seam.BindingCoordinate{VendorModelID: "claude-opus-5-5"}, Keyframe: firstFrame,
		History: seam.Transcript{}.WithRetainedContextSummary("same retained continuity summary")}
	firstBody, err := codec.EncodeBody(first)
	if err != nil {
		t.Fatal(err)
	}
	firstSections := anthropicRequestSections(firstBody)
	observeWireManifest("cross-user-turn", firstBody, firstSections)

	response := seam.TextContent("first assistant answer")
	// ordinaryToolBoundary records the assistant tool_use and its user-role
	// tool_result before later host context is appended at the boundary.
	appendContext := seam.HostPromptAppend{AfterSequence: 2, Text: "host context added after first dispatch"}
	prior := seam.TranscriptEntry{Input: seam.TextContent("first accepted input"), Response: &response,
		SentKeyframe: &firstFrame, HostPromptAppends: []seam.HostPromptAppend{appendContext},
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
			{Sequence: 0, Role: seam.WorkingTurnUser, Content: seam.TextContent("first accepted input")},
			{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: response},
		}}}
	loop := seam.DispatchRequest{Command: seam.SendCommand{Input: seam.TextContent("first accepted input")},
		Binding: seam.BindingCoordinate{VendorModelID: "claude-opus-5-5"}, Keyframe: firstFrame,
		History: seam.Transcript{}.WithRetainedContextSummary("same retained continuity summary"),
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
			{Sequence: 0, Role: seam.WorkingTurnUser, Content: seam.TextContent("first accepted input")},
			{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: toolUse},
			{Sequence: 2, Role: seam.WorkingTurnUser, Content: toolResult},
		}}, HostPromptAppends: []seam.HostPromptAppend{appendContext}}
	loopBody, err := codec.EncodeBody(loop)
	if err != nil {
		t.Fatal(err)
	}
	loopSections := anthropicRequestSections(loopBody)
	if manifest := observeWireManifest("cross-user-turn", loopBody, loopSections); manifest.ChangeKind != "appended" {
		t.Fatalf("post-send host context did not append after the sent turn: %+v", manifest)
	}
	secondCall := seam.ToolCall{ID: "lookup-2", Name: "lookup", Arguments: json.RawMessage(`{"q":"second"}`)}
	secondResult := seam.ToolResult{ToolCallID: secondCall.ID, Content: seam.TextContent("second result")}
	loop.WorkingTurns.Turns = append(loop.WorkingTurns.Turns,
		seam.WorkingTurn{Sequence: 3, Role: seam.WorkingTurnAssistant, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &secondCall}}}},
		seam.WorkingTurn{Sequence: 4, Role: seam.WorkingTurnUser, Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolResult, ToolResult: &secondResult}}}})
	continuedBody, err := codec.EncodeBody(loop)
	if err != nil {
		t.Fatal(err)
	}
	continuedSections := anthropicRequestSections(continuedBody)
	continuedManifest := observeWireManifest("cross-user-turn", continuedBody, continuedSections)
	if continuedManifest.ChangeKind != "appended" {
		for i := range loopSections {
			if i >= len(continuedSections) || !sameWireContent(loopSections[i], continuedSections[i]) {
				t.Fatalf("next tool loop changed section %d: before=%+v after=%+v manifest=%+v", i, loopSections[i], continuedSections[i], continuedManifest)
			}
		}
		t.Fatalf("next tool loop changed its content prefix: %+v", continuedManifest)
	}
	if len(continuedManifest.CachePointChanges) == 0 || continuedManifest.BodySHA256 != wireContextDigest(continuedBody) {
		t.Fatalf("wire diagnostic omitted exact body hash or breakpoint movement: %+v", continuedManifest)
	}
	if len(continuedSections) <= len(loopSections) {
		t.Fatal("next tool loop did not append its new content after the host context")
	}
	prior.WorkingTurns = loop.WorkingTurns
	secondFrame := "[Gormlin harness keyframe] second user turn"
	second := seam.DispatchRequest{Command: seam.SendCommand{Input: seam.TextContent("second accepted input")},
		Binding: seam.BindingCoordinate{VendorModelID: "claude-opus-5-5"}, Keyframe: secondFrame,
		History: (seam.Transcript{Entries: []seam.TranscriptEntry{prior}}).WithRetainedContextSummary("same retained continuity summary"),
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser,
			Content: seam.TextContent("second accepted input")}}}}
	second.History = second.History.WithRetainedSentKeyframes()
	secondBody, err := codec.EncodeBody(second)
	if err != nil {
		t.Fatal(err)
	}
	secondSections := anthropicRequestSections(secondBody)
	manifest := observeWireManifest("cross-user-turn", secondBody, secondSections)
	if manifest.ChangeKind != "appended" {
		t.Fatalf("new user turn rewrote a retained request prefix: %+v", manifest)
	}
	if len(continuedSections) == 0 || len(secondSections) <= len(continuedSections) {
		t.Fatalf("next user turn did not extend the retained tool-loop request: prior=%d second=%d", len(continuedSections), len(secondSections))
	}
	for i := range continuedSections {
		if !sameWireContent(continuedSections[i], secondSections[i]) {
			t.Fatalf("section %d changed across user turns: before=%+v after=%+v", i, continuedSections[i], secondSections[i])
		}
	}
	joined := string(secondBody)
	if !strings.Contains(joined, firstFrame) || !strings.Contains(joined, secondFrame) || !strings.Contains(joined, appendContext.Text) ||
		strings.Contains(first.Command.Input.Blocks[0].Text, firstFrame) || strings.Contains(second.Command.Input.Blocks[0].Text, secondFrame) ||
		!strings.Contains(joined, `"type":"tool_use"`) || !strings.Contains(joined, `"type":"tool_result"`) ||
		!strings.Contains(joined, `"tool_use_id":"lookup-1"`) || !strings.Contains(joined, `"tool_use_id":"lookup-2"`) {
		t.Fatal("wire did not carry both hidden frames while accepted user text stayed exact")
	}
}

func TestAnthropicManifestAnchorsCheckpointSummaryAtRetainedSegmentStart(t *testing.T) {
	codec := anthropicRequestCodec{maxTokens: 512}
	frame := "[Gormlin harness keyframe] summary case"
	first := seam.DispatchRequest{Command: seam.SendCommand{Envelope: seam.Envelope{OperationID: "summary-prefix"},
		Input: seam.TextContent("first input")}, Binding: seam.BindingCoordinate{VendorModelID: "claude-opus-5-5"},
		Keyframe: frame, History: seam.Transcript{}.WithRetainedContextSummary("same summary")}
	firstBody, err := codec.EncodeBody(first)
	if err != nil {
		t.Fatal(err)
	}
	firstSections := anthropicRequestSections(firstBody)
	observeWireManifest("summary-prefix", firstBody, firstSections)
	answer := seam.TextContent("answer")
	prior := seam.TranscriptEntry{Input: first.Command.Input, Response: &answer, SentKeyframe: &frame,
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{
			{Sequence: 0, Role: seam.WorkingTurnUser, Content: first.Command.Input},
			{Sequence: 1, Role: seam.WorkingTurnAssistant, Content: answer},
		}}}
	next := seam.DispatchRequest{Command: seam.SendCommand{Envelope: seam.Envelope{OperationID: "summary-prefix"},
		Input: seam.TextContent("next input")}, Binding: first.Binding, Keyframe: "next turn frame",
		History: (seam.Transcript{Entries: []seam.TranscriptEntry{prior}}).WithRetainedContextSummary("same summary"),
		WorkingTurns: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser,
			Content: seam.TextContent("next input")}}}}
	next.History = next.History.WithRetainedSentKeyframes()
	nextBody, err := codec.EncodeBody(next)
	if err != nil {
		t.Fatal(err)
	}
	manifest := observeWireManifest("summary-prefix", nextBody, anthropicRequestSections(nextBody))
	if manifest.ChangeKind != "appended" ||
		manifest.BodySHA256 != wireContextDigest(nextBody) {
		t.Fatalf("checkpoint summary moved from the retained segment start: %+v", manifest)
	}
	nextSections := anthropicRequestSections(nextBody)
	for i := range firstSections {
		if i >= len(nextSections) || !sameWireContent(firstSections[i], nextSections[i]) {
			t.Fatalf("checkpoint summary section %d changed: before=%+v after=%+v", i, firstSections[i], nextSections[i])
		}
	}
}

func TestAnthropicManifestDoesNotFingerprintHiddenThinkingSections(t *testing.T) {
	body := []byte(`{"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"private","signature":"secret"},{"type":"redacted_thinking","data":"private"}]}]}`)
	sections := anthropicRequestSections(body)
	if len(sections) != 2 || !sections[0].Excluded || !sections[1].Excluded ||
		sections[0].SHA256 != "" || sections[0].WireSHA256 != "" || sections[1].SHA256 != "" || sections[1].WireSHA256 != "" {
		t.Fatalf("hidden thinking content received a section fingerprint: %+v", sections)
	}
	if got := observeWireManifest("hidden-thinking", body, sections).BodySHA256; got != wireContextDigest(body) {
		t.Fatal("manifest dropped the exact full-body diagnostic hash")
	}
}
