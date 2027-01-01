package openai

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// 819: an operator attachment is a native content part on an OpenAI route.
// These tests read the actual bytes an endpoint would receive, because the two
// defects they guard are both silent: the document case only admitted the
// subscription route, and the Responses encoder emitted a user message only
// when its parts held an image, so a file-only turn vanished from the body.

func TestResponsesAPICarriesAFileOnlyAttachment(t *testing.T) {
	raw := responsesBody(t, attachmentRequest(RouteType, "gpt-6-luna",
		hydratedDocument(t, "report.pdf", "application/pdf", "%PDF-1.7 quarterly revenue")))
	parts := responsesContentParts(t, raw, "user")
	if len(parts) != 1 || rawField(parts[0], "type") != "input_file" || rawField(parts[0], "filename") != "report.pdf" {
		t.Fatalf("the file-only turn went as %v", parts)
	}
	if data := rawField(parts[0], "file_data"); !strings.HasPrefix(data, "data:application/pdf;base64,") {
		t.Fatalf("file_data = %q", data)
	}
	if bytes.Contains(raw, []byte("input_image")) || bytes.Contains(raw, []byte("image_url")) {
		t.Fatalf("a file-only turn carried image content: %s", raw)
	}
}

func TestResponsesAPIPreservesAttachmentOrderInAMixedTurn(t *testing.T) {
	req := attachmentRequest(RouteType, "gpt-6-luna",
		seam.ContentBlock{Type: seam.ContentBlockText, Text: "compare these:"},
		hydratedDocument(t, "report.pdf", "application/pdf", "%PDF-1.7"),
		seam.ContentBlock{Type: seam.ContentBlockText, Text: "with the numbers:"},
		hydratedDocument(t, "numbers.csv", "text/csv", "quarter,revenue\nQ1,42\n"))
	prepared, _, err := encodeRequest(req, nil)
	if err != nil || bytes.Count(prepared, []byte("compare these:")) != 1 {
		t.Fatalf("prepared multipart body must carry the text exactly once: %v", err)
	}
	parts := responsesContentParts(t, responsesBody(t, req), "user")
	want := []struct{ kind, text, name string }{
		{"input_text", "compare these:", ""},
		{"input_file", "", "report.pdf"},
		{"input_text", "with the numbers:", ""},
		{"input_file", "", "numbers.csv"},
	}
	if len(parts) != len(want) {
		t.Fatalf("mixed turn parts = %v", parts)
	}
	for i, w := range want {
		if kind := rawField(parts[i], "type"); kind != w.kind {
			t.Fatalf("part %d is %q, want %q", i, kind, w.kind)
		}
		if w.kind == "input_text" && rawField(parts[i], "text") != w.text {
			t.Fatalf("part %d text = %q", i, rawField(parts[i], "text"))
		}
		if w.kind == "input_file" && rawField(parts[i], "filename") != w.name {
			t.Fatalf("part %d filename = %q", i, rawField(parts[i], "filename"))
		}
	}
}

func TestChatCompletionsCarriesAFileOnlyAttachmentAsNestedFile(t *testing.T) {
	req := attachmentRequest(RouteType, "gpt-4o-mini",
		hydratedDocument(t, "report.pdf", "application/pdf", "%PDF-1.7"))
	body, _, err := encodeRequest(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Messages []struct {
			Role    string `json:"role"`
			Content []struct {
				Type string `json:"type"`
				File struct {
					Filename string `json:"filename"`
					FileData string `json:"file_data"`
				} `json:"file"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire.Messages) != 1 || wire.Messages[0].Role != "user" || len(wire.Messages[0].Content) != 1 {
		t.Fatalf("the file-only chat turn went as %s", body)
	}
	part := wire.Messages[0].Content[0]
	if part.Type != "file" || part.File.Filename != "report.pdf" ||
		!strings.HasPrefix(part.File.FileData, "data:application/pdf;base64,") {
		t.Fatalf("chat file part = %+v", part)
	}
	if bytes.Contains(body, []byte("image_url")) {
		t.Fatalf("a file-only chat turn carried image content: %s", body)
	}
}

func TestChatCompletionsKeepsAttachmentOrderInAMixedTurn(t *testing.T) {
	body, _, err := encodeRequest(attachmentRequest(RouteType, "gpt-4o-mini",
		seam.ContentBlock{Type: seam.ContentBlockText, Text: "read this:"},
		hydratedDocument(t, "report.pdf", "application/pdf", "%PDF-1.7"),
		seam.ContentBlock{Type: seam.ContentBlockText, Text: "then answer."}), nil)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Messages []struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
				File struct {
					Filename string `json:"filename"`
				} `json:"file"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire.Messages) != 1 {
		t.Fatalf("the mixed chat turn went as %s", body)
	}
	content := wire.Messages[0].Content
	if len(content) != 3 || content[0].Type != "text" || content[0].Text != "read this:" ||
		content[1].Type != "file" || content[1].File.Filename != "report.pdf" ||
		content[2].Type != "text" || content[2].Text != "then answer." {
		t.Fatalf("mixed chat parts = %+v", content)
	}
}

func TestChatCompletionsCarriesAudioAsInputAudio(t *testing.T) {
	models := discoveredAudioInventory(t)
	for _, tc := range []struct{ id, mediaType, format string }{
		{"gpt-audio", "audio/wav", "wav"},
		{"gpt-4o-audio-preview-2024-12-17", "audio/mpeg", "mp3"},
	} {
		model, ok := models[tc.id]
		if !ok || model.UnavailableReason != "" {
			t.Fatalf("%s not selectable: %+v", tc.id, model)
		}
		req := attachmentRequest(RouteType, model.ID, hydratedDocument(t, "clip", tc.mediaType, "RIFF"+tc.format))
		req.RouteModel = &seam.RouteModelCoordinate{Capabilities: model.Capabilities}
		if !(&Adapter{}).SupportsFileInputFor(req, req.Command.Input.Blocks[0]) {
			t.Fatalf("%s would deliver %s locally", model.ID, tc.mediaType)
		}
		body, _, err := encodeRequest(req, nil)
		if err != nil {
			t.Fatal(err)
		}
		var wire struct {
			Messages []struct {
				Content []struct {
					Type       string `json:"type"`
					InputAudio struct {
						Data   string `json:"data"`
						Format string `json:"format"`
					} `json:"input_audio"`
				} `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(body, &wire); err != nil {
			t.Fatal(err)
		}
		if len(wire.Messages) != 1 || len(wire.Messages[0].Content) != 1 {
			t.Fatalf("%s turn went as %s", tc.mediaType, body)
		}
		part := wire.Messages[0].Content[0]
		if want := base64.StdEncoding.EncodeToString([]byte("RIFF" + tc.format)); part.Type != "input_audio" ||
			part.InputAudio.Format != tc.format || part.InputAudio.Data != want {
			t.Fatalf("%s part = %+v, want format %q over %q", tc.mediaType, part, tc.format, want)
		}
	}
}

func TestAudioIsRefusedWithoutChatAudioCapability(t *testing.T) {
	block := hydratedDocument(t, "clip.wav", "audio/wav", "RIFFwav")
	for _, req := range []seam.DispatchRequest{
		attachmentRequest(RouteType, "gpt-6-luna", block),
		attachmentRequest(SubscriptionRouteType, "gpt-6.2", block),
		attachmentRequest(RouteType, "gpt-4o-audio-preview", block),
	} {
		if _, _, err := encodeRequest(req, nil); err == nil {
			t.Fatalf("accepted audio without chat audio capability: %+v", req.Binding)
		}
	}
	prepared := []byte(`{"model":"gpt-6","messages":[{"role":"user","parts":[{"type":"audio","file_data":"AAAA","filename":"wav"}]}]}`)
	if _, err := encodeResponsesRequest(prepared); err == nil {
		t.Fatal("Responses accepted prepared audio")
	}
	if _, err := encodeSubscriptionResponsesRequest(prepared); err == nil {
		t.Fatal("subscription Responses accepted prepared audio")
	}
}

func TestSubscriptionResponsesCarriesAFileOnlyAttachment(t *testing.T) {
	req := attachmentRequest(SubscriptionRouteType, "gpt-6.2",
		hydratedDocument(t, "report.pdf", "application/pdf", "%PDF-1.7"))
	req.Command.ConversationID = "conv_attachments"
	chat, _, err := encodeRequest(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := encodeSubscriptionResponsesRequest(chat)
	if err != nil {
		t.Fatal(err)
	}
	parts := responsesContentParts(t, raw, "user")
	if len(parts) != 1 || rawField(parts[0], "type") != "input_file" || rawField(parts[0], "filename") != "report.pdf" {
		t.Fatalf("the subscription file-only turn went as %v", parts)
	}
}

func TestCompatHostRefusesAnAttachmentInsteadOfAnInvalidPart(t *testing.T) {
	req := attachmentRequest(RouteType, "gpt-4o-mini",
		hydratedDocument(t, "report.pdf", "application/pdf", "%PDF-1.7"))
	body, _, err := encodeRequestWith(req, nil, ChatRequestOptions{Compat: true})
	var refusal *provider.RequestRefusal
	if !errors.As(err, &refusal) || refusal.Reason != "unsupported_content_block" {
		t.Fatalf("a compat host took a file part: body %s, err %v", body, err)
	}
}

// attachmentRequest is one user turn: the given blocks in order, nothing else.
func attachmentRequest(routeTypeID seam.OpaqueID, model string, blocks ...seam.ContentBlock) seam.DispatchRequest {
	req := seam.DispatchRequest{Binding: seam.BindingCoordinate{RouteTypeID: routeTypeID, VendorModelID: model}}
	req.Command.Input = seam.Content{Blocks: blocks}
	return req
}

// hydratedDocument and hydratedBlock are the transient dispatch blocks the
// message authority builds: the immutable object reference plus the bytes as
// base64 JSON. Canonical content keeps only the reference.
func hydratedDocument(t *testing.T, name, mediaType, body string) seam.ContentBlock {
	t.Helper()
	return hydratedBlock(t, seam.ContentBlockDocument, name, mediaType, body)
}

func hydratedBlock(t *testing.T, kind seam.ContentBlockType, name, mediaType, body string) seam.ContentBlock {
	t.Helper()
	data, err := json.Marshal(struct {
		Encoding string `json:"encoding"`
		Data     string `json:"data"`
	}{Encoding: "base64", Data: base64.StdEncoding.EncodeToString([]byte(body))})
	if err != nil {
		t.Fatal(err)
	}
	return seam.ContentBlock{Type: kind, URI: "gormlin-objects://sha256/" + strings.Repeat("0", 64),
		Filename: name, MediaType: mediaType, Size: int64(len(body)), Data: data}
}

func responsesBody(t *testing.T, req seam.DispatchRequest) []byte {
	t.Helper()
	chat, _, err := encodeRequest(req, nil)
	if err != nil {
		t.Fatalf("encode %s: %v", req.Binding.RouteTypeID, err)
	}
	raw, err := encodeResponsesRequest(chat)
	if err != nil {
		t.Fatalf("responses: %v", err)
	}
	return raw
}

// responsesContentParts returns the ordered content parts of the named role's
// input item, failing when the item is missing or carries plain text instead.
func responsesContentParts(t *testing.T, raw []byte, role string) []map[string]json.RawMessage {
	t.Helper()
	for _, item := range rawInputItems(t, raw) {
		var envelope struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		}
		if err := json.Unmarshal(item, &envelope); err != nil {
			t.Fatalf("input item is not an object: %s", item)
		}
		if envelope.Role != role {
			continue
		}
		var parts []map[string]json.RawMessage
		if err := json.Unmarshal(envelope.Content, &parts); err != nil {
			t.Fatalf("role %q content is not ordered parts: %s", role, envelope.Content)
		}
		return parts
	}
	t.Fatalf("no %q input item in %s", role, raw)
	return nil
}

func rawField(part map[string]json.RawMessage, key string) string {
	var value string
	_ = json.Unmarshal(part[key], &value)
	return value
}
