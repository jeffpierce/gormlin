package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestLargeImageSignatureDecodesAndReplaysExactly(t *testing.T) {
	binding := testBinding()
	signature := strings.Repeat("s", (256<<10)+1)
	content := &wireContent{Parts: []wirePart{{
		ThoughtSignature: signature, InlineData: json.RawMessage(`{"mimeType":"image/png","data":"aGVsbG8="}`),
	}}}
	reply := wireResponse{Candidates: []wireCandidate{{Content: content, FinishReason: "STOP"}}}
	raw, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	sink := &testSink{}
	d := newDecoder(seam.DispatchRequest{}, sink, binding, "")
	if err := d.run(context.Background(), bytes.NewReader(raw)); err != nil {
		t.Fatalf("image signature over the text limit was refused: %v", err)
	}
	if d.out.AssistantContent == nil || len(d.out.AssistantContent.Blocks) != 1 ||
		d.out.AssistantContent.Blocks[0].ProviderPart == nil || d.out.AssistantContent.Blocks[0].ProviderPart.Signature != signature {
		t.Fatal("decoded image did not retain its exact signature")
	}
	var emitted bool
	for _, event := range sink.events {
		if event.EventType == seam.StreamContentDelta && event.Delta != nil && len(event.Delta.Blocks) == 1 && event.Delta.Blocks[0].Type == seam.ContentBlockImage {
			emitted = event.Delta.Blocks[0].ProviderPart != nil && event.Delta.Blocks[0].ProviderPart.Signature == signature
		}
	}
	if !emitted {
		t.Fatal("decoder dropped the signature before message persistence could retain canonical state")
	}

	block := d.out.AssistantContent.Blocks[0]
	block.URI = "gormlin-objects://sha256/aa/bb/aabb" + strings.Repeat("0", 60)
	block.Data = json.RawMessage(`{"encoding":"base64","data":"aGVsbG8="}`)
	block.MediaType, block.Size = "image/png", 5
	block.Generated = &seam.GeneratedMedia{Tool: seam.GeneratedToolGeminiInlineData, RouteTypeID: binding.RouteTypeID,
		AccountID: binding.AccountID, Model: strings.TrimPrefix(binding.VendorModelID, "models/")}
	builder := requestBuilder{binding: binding, plan: &requestPlan{}}
	replayed, err := builder.parts("model", block)
	if err != nil {
		t.Fatal(err)
	}
	if len(replayed) != 1 || replayed[0].ThoughtSignature != signature || !rawPresent(replayed[0].InlineData) {
		t.Fatal("signed image was not replayed as the original signed inlineData part")
	}
	wire, err := json.Marshal(replayed)
	if err != nil || !bytes.Contains(wire, []byte(`"thoughtSignature":"`+signature+`"`)) {
		t.Fatal("request encoding did not preserve the signature exactly")
	}
}

func TestOversizedTextSignatureFailsWithPartReceiptFacts(t *testing.T) {
	signature := strings.Repeat("s", (256<<10)+1)
	d := newDecoder(seam.DispatchRequest{}, nil, testBinding(), "")
	err := d.acceptPart(wirePart{Text: "visible", textPresent: true, ThoughtSignature: signature})
	var refusal *protocolError
	if !errors.As(err, &refusal) || refusal.reason != "thought_signature_invalid" {
		t.Fatalf("oversized text signature error = %v", err)
	}
	if !refusal.hasPart || refusal.partIndex != 0 || refusal.hasInlineData || refusal.inlineMIMEType != "" ||
		refusal.thought || refusal.signatureBytes != len(signature) {
		t.Fatalf("part refusal facts = %+v", refusal)
	}

	var logged bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logged, nil)).With("operation_id", "op-signature-test")
	obs := &dispatchObs{log: logger, started: time.Now()}
	ctx := context.Background()
	obs.partRefused(ctx, refusal)
	obs.ended(ctx, seam.DispatchOutcome{}, d.tally, refusal)
	for _, field := range []string{`"level":"INFO"`, `"msg":"gemini response part refused"`, `"msg":"gemini dispatch ended"`,
		`"operation_id":"op-signature-test"`, `"decision":"refuse_response_part"`, `"cause":"thought_signature_invalid"`,
		`"reason":"thought_signature_invalid"`, `"part_index":0`, `"has_inline_data":false`, `"inline_mime_type":""`, `"thought":false`,
		`"signature_bytes":262145`} {
		if !strings.Contains(logged.String(), field) {
			t.Fatalf("receipt did not include %s: %s", field, logged.String())
		}
	}
	if strings.Contains(logged.String(), signature) {
		t.Fatal("receipt exposed signature content")
	}
}
