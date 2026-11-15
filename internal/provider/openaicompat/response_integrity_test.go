package openaicompat

import (
	"context"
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
func integrityRun(sink seam.StreamSink) *run {
	return &run{a: &Adapter{host: "synthetic"}, l: slog.New(slog.NewTextHandler(io.Discard, nil)), sink: sink, began: time.Now()}
}

func TestProviderIntegrityBareJSONAndRefusal(t *testing.T) {
	sink := &recordingSink{}
	r := integrityRun(sink)
	body := `{ "choices": [{ "message": {"content":"answer","reasoning":"thought","tool_calls":[{"id":"call","function":{"name":"synthetic","arguments":"{}"}}]}, "finish_reason":"tool_calls" }] }`
	body = strings.ReplaceAll(body, ",", ",\n")
	out, err := r.stream(context.Background(), strings.NewReader(body), seam.DispatchOutcome{})
	if err != nil || out.AssistantContent == nil || len(out.ToolCalls) != 1 || sink.text(seam.StreamContentDelta) != "answer" || sink.text(seam.StreamReasoningDelta) != "thought" {
		t.Fatalf("bare JSON lost: %+v %v", out, err)
	}
	sink = &recordingSink{}
	r = integrityRun(sink)
	body = `{"choices":[{"message":{"refusal":"Cannot comply"},"finish_reason":"stop"}]}`
	out, err = r.stream(context.Background(), strings.NewReader(body), seam.DispatchOutcome{})
	if err == nil || out.Failure == nil || out.Failure.UnderlyingCause.Type != "refusal" || sink.text(seam.StreamContentDelta) != "Cannot comply" {
		t.Fatalf("refusal lost: %+v %v", out, err)
	}
}

func TestProviderIntegrityUsageSurvivesEarlyExits(t *testing.T) {
	cause := errors.New("synthetic interruption")
	wire := `data: {"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":3}}` + "\n\n"
	r := integrityRun(&recordingSink{})
	out, err := r.stream(context.Background(), io.MultiReader(strings.NewReader(wire), integrityReadFailure{cause}), seam.DispatchOutcome{})
	if !errors.Is(err, cause) || out.Usage == nil || !r.usageFinal {
		t.Fatalf("stream usage lost: %+v %v", out, err)
	}
	body := `{"choices":[{"message":{"content":"answer"},"finish_reason":"stop"}],"usage":{"prompt_tokens":12,"completion_tokens":3}}`
	r = integrityRun(integritySinkFailure{cause})
	out, err = r.single(context.Background(), strings.NewReader(body), seam.DispatchOutcome{})
	if !errors.Is(err, cause) || out.Usage == nil || !r.usageFinal {
		t.Fatalf("single usage lost: %+v %v", out, err)
	}
	r = integrityRun(&recordingSink{})
	_, err = r.single(context.Background(), integrityReadFailure{cause}, seam.DispatchOutcome{})
	if !errors.Is(err, cause) {
		t.Fatalf("decode cause lost: %v", err)
	}
}
