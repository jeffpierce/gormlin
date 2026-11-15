package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type integrityReadFailure struct{ err error }

func (r integrityReadFailure) Read([]byte) (int, error) { return 0, r.err }

type integritySinkFailure struct{ err error }

func (s integritySinkFailure) Emit(seam.StreamEvent) error { return s.err }

func TestProviderIntegrityDecoderCauses(t *testing.T) {
	cause := errors.New("synthetic read interruption")
	var value any
	err := decodeBounded(io.MultiReader(strings.NewReader("{"), integrityReadFailure{cause}), &value)
	if !errors.Is(err, cause) || strings.Contains(err.Error(), "exceeds bound") {
		t.Fatalf("read cause: %v", err)
	}
	err = decodeBounded(strings.NewReader("{!"), &value)
	var syntax *json.SyntaxError
	if !errors.As(err, &syntax) {
		t.Fatalf("decode cause: %v", err)
	}
	_, err = (&Adapter{}).single(context.Background(), seam.DispatchRequest{}, &recordingSink{}, integrityReadFailure{cause}, seam.DispatchOutcome{})
	if !errors.Is(err, cause) {
		t.Fatalf("single lost cause: %v", err)
	}
}

func TestProviderIntegrityHTTPDiagnosticExcludesBody(t *testing.T) {
	var logs bytes.Buffer
	obs := &dispatchObs{log: slog.New(slog.NewTextHandler(&logs, nil)), started: time.Now()}
	rejection := &HTTPError{Code: 400, ProviderCode: "unsupported_parameter", Param: "input", Message: "synthetic private body"}
	obs.ended(context.Background(), seam.DispatchOutcome{}, errors.Join(rejection, errors.New("synthetic sink failure")))
	if strings.Contains(logs.String(), rejection.Message) || !strings.Contains(logs.String(), "unsupported_parameter") {
		t.Fatalf("unsafe or unhelpful log: %s", logs.String())
	}
	if rejection.Message != "synthetic private body" {
		t.Fatal("operator detail lost")
	}
}

type integrityDebugHandler struct{ enabled bool }

func (h *integrityDebugHandler) Enabled(context.Context, slog.Level) bool  { return true }
func (h *integrityDebugHandler) Handle(context.Context, slog.Record) error { return nil }
func (h *integrityDebugHandler) WithAttrs([]slog.Attr) slog.Handler        { return h }
func (h *integrityDebugHandler) WithGroup(string) slog.Handler             { return h }
func (h *integrityDebugHandler) ModuleEnabled(module string, level slog.Level) bool {
	return module == "provider.openai" && level == slog.LevelDebug && h.enabled
}
func TestProviderIntegrityDebugSelectionIsLive(t *testing.T) {
	h := &integrityDebugHandler{}
	obs := &dispatchObs{log: slog.New(h)}
	if obs.debugEnabled(context.Background()) {
		t.Fatal("slog.Enabled bypassed module selection")
	}
	h.enabled = true
	if !obs.debugEnabled(context.Background()) {
		t.Fatal("live enable not observed")
	}
	h.enabled = false
	if obs.debugEnabled(context.Background()) {
		t.Fatal("live disable not observed")
	}
}

func TestProviderIntegrityChatUsageSurvivesFailure(t *testing.T) {
	cause := errors.New("synthetic stream interruption")
	wire := `data: {"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":3}}` + "\n\n"
	obs := &dispatchObs{events: map[string]int{}, handled: map[string]bool{}}
	ctx := withObs(context.Background(), obs)
	out, err := (&Adapter{}).stream(ctx, seam.DispatchRequest{}, &recordingSink{}, io.MultiReader(strings.NewReader(wire), integrityReadFailure{cause}), seam.DispatchOutcome{})
	if !errors.Is(err, cause) || out.Usage == nil || !obs.chatUsageFinal {
		t.Fatalf("lost usage: %+v %v", out, err)
	}
	wire = `data: {"choices":[{"delta":{"content":"answer"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":3}}` + "\n\n"
	out, err = (&Adapter{}).stream(ctx, seam.DispatchRequest{}, integritySinkFailure{cause}, strings.NewReader(wire), seam.DispatchOutcome{})
	if !errors.Is(err, cause) || out.Usage == nil {
		t.Fatalf("sink lost usage: %+v %v", out, err)
	}
}

func TestProviderIntegrityMissingTextFailsWithoutCanonicalReplacement(t *testing.T) {
	wire := `data: {"type":"response.output_text.delta","item_id":"a","content_index":0,"delta":"first"}` + "\n\n" +
		`data: {"type":"response.completed","response":{"status":"completed","output":[{"id":"b","type":"message","content":[{"type":"output_text","text":"second"}]}]}}` + "\n\n"
	sink := &recordingSink{}
	out, err := (&Adapter{}).responses(context.Background(), seam.DispatchRequest{Command: seam.SendCommand{Stream: true}}, sink, strings.NewReader(wire), seam.DispatchOutcome{})
	var rejection *responseRejection
	if !errors.As(err, &rejection) || rejection.code != "streamed_text_missing" || out.AssistantContent != nil || out.TerminalEventType == seam.StreamMessageCompleted {
		t.Fatalf("lost text accepted: %+v %v", out, err)
	}
}

func TestProviderIntegrityOmittedDoneImageRetained(t *testing.T) {
	req := seam.DispatchRequest{}
	images := newResponsesImages(req)
	images.blocks["image"] = seam.ContentBlock{Type: seam.ContentBlockImage, ProviderItemID: "image"}
	response := responsesWire{Status: "completed", Output: []responsesOutputItem{{ID: "text", Type: "message", Content: []responsesContentPart{{Type: "output_text", Text: "answer"}}}}}
	out, err := finishResponses(context.Background(), req, &recordingSink{}, response, seam.DispatchOutcome{}, newResponsesText(), nil, 1, images)
	if err != nil || out.AssistantContent == nil || len(out.AssistantContent.Blocks) != 2 || out.AssistantContent.Blocks[1].ProviderItemID != "image" {
		t.Fatalf("image lost: %+v %v", out, err)
	}
}
