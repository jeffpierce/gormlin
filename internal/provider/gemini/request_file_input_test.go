package gemini

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A file the operator attaches is persisted as a document block naming an
// immutable object. The message authority hydrates a detached dispatch copy and
// asks SupportsFileInputFor, per file, whether this route carries it; a false
// answer sends the model a local file it can read with tools instead. These
// tests check the actual wire bytes, because a capability that promises more
// than the encoder emits loses the attachment silently: the model is told an
// attachment follows and no bytes reach Google.
//
// Google takes audio, video and documents as inlineData
// (ai.google.dev/gemini-api/docs/video-understanding, read 2026-12-31). Types
// the encoder drops must answer false: ZIP and Office documents are not Gemini
// file inputs; common OS video names are normalized at the provider boundary.

const geminiFileInputModel = "models/gemini-2.5-flash"

// hydratedFileBlock is the block the message authority hands the adapter: the
// object reference is read and its bytes ride Data as the transient base64
// envelope.
func hydratedFileBlock(kind seam.ContentBlockType, mediaType, filename, body string) seam.ContentBlock {
	data, _ := json.Marshal(struct {
		Encoding string `json:"encoding"`
		Data     string `json:"data"`
	}{"base64", base64.StdEncoding.EncodeToString([]byte(body))})
	return seam.ContentBlock{Type: kind, MediaType: mediaType, Filename: filename, Size: int64(len(body)), Data: data}
}

func fileInputRequest(blocks ...seam.ContentBlock) seam.DispatchRequest {
	req := seam.DispatchRequest{Binding: seam.BindingCoordinate{
		AccountID: "acct", RouteInstanceID: "route", RouteTypeID: RouteType,
		VendorModelID: geminiFileInputModel, ExecutionMode: seam.ExecutionModeOrdinary,
	}}
	req.Command.Input = seam.Content{Blocks: blocks}
	return req
}

type fileInputWirePart struct {
	Text       string `json:"text"`
	InlineData *struct {
		MimeType string `json:"mimeType"`
		Data     string `json:"data"`
	} `json:"inlineData"`
}

func userTurnWireParts(t *testing.T, raw []byte) []fileInputWirePart {
	t.Helper()
	var body struct {
		Contents []struct {
			Role  string              `json:"role"`
			Parts []fileInputWirePart `json:"parts"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("request body is not JSON: %v", err)
	}
	if len(body.Contents) != 1 || body.Contents[0].Role != "user" {
		t.Fatalf("contents = %+v, want exactly one user turn", body.Contents)
	}
	return body.Contents[0].Parts
}

// A claimed file must arrive as inlineData carrying its own bytes, after a
// caption that names it: an attachment-only message and a mixed message both.
func TestNativeFileInputReachesInlineData(t *testing.T) {
	adapter := &Adapter{}
	cases := []struct{ mediaType, filename, body string }{
		{"video/mp4", "clip.mp4", "mp4 marker bytes for the wire"},
		{"video/3gpp", "phone.3gp", "3gpp marker bytes for the wire"},
		{"audio/wav", "note.wav", "wav marker bytes for the wire"},
		{"audio/flac", "note.flac", "flac marker bytes for the wire"},
		{"application/pdf", "report.pdf", "pdf marker bytes for the wire"},
		{"image/png", "shot.png", "png marker bytes for the wire"},
	}
	for _, c := range cases {
		t.Run(c.mediaType, func(t *testing.T) {
			block := hydratedFileBlock(seam.ContentBlockDocument, c.mediaType, c.filename, c.body)
			if !adapter.SupportsFileInputFor(fileInputRequest(seam.ContentBlock{Type: seam.ContentBlockText, Text: "look at this"}), block) {
				t.Fatalf("%s is not claimed as native file input", c.mediaType)
			}
			raw, plan, err := buildRequest(fileInputRequest(block), nil)
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			parts := userTurnWireParts(t, raw)
			if len(parts) != 2 || parts[0].InlineData != nil {
				t.Fatalf("parts = %+v, want a caption part then inlineData", parts)
			}
			if !strings.Contains(parts[0].Text, c.mediaType) || !strings.Contains(parts[0].Text, c.filename) {
				t.Fatalf("caption %q does not name the media type and filename", parts[0].Text)
			}
			blob := parts[1].InlineData
			if blob == nil || blob.MimeType != c.mediaType {
				t.Fatalf("inlineData = %+v, want mimeType %s", blob, c.mediaType)
			}
			decoded, err := base64.StdEncoding.DecodeString(blob.Data)
			if err != nil || string(decoded) != c.body {
				t.Fatalf("inlineData bytes = %q (%v), want %q", string(decoded), err, c.body)
			}
			if plan.media.userParts != 1 || plan.media.bytes != int64(len(c.body)) || len(plan.media.withheld) != 0 {
				t.Fatalf("plan media = %+v, want one sent part of %d bytes and nothing withheld", plan.media, len(c.body))
			}
		})
	}
}

// A prompt and a file keep their order, and a file with no prompt still forms
// one user turn (the attachment-only message the picker allows).
func TestMixedTextAndFileKeepTheirOrder(t *testing.T) {
	clip := hydratedFileBlock(seam.ContentBlockDocument, "video/mp4", "clip.mp4", "mp4 marker bytes")
	raw, _, err := buildRequest(fileInputRequest(seam.ContentBlock{Type: seam.ContentBlockText, Text: "what happens here?"}, clip), nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	parts := userTurnWireParts(t, raw)
	if len(parts) != 3 || parts[0].Text != "what happens here?" || parts[0].InlineData != nil ||
		parts[1].InlineData != nil || parts[2].InlineData == nil {
		t.Fatalf("parts = %+v, want prompt, caption, inlineData in that order", parts)
	}
	decoded, err := base64.StdEncoding.DecodeString(parts[2].InlineData.Data)
	if err != nil || string(decoded) != "mp4 marker bytes" {
		t.Fatalf("inlineData bytes = %q (%v)", string(decoded), err)
	}
}

// Valid UTF-8 text is not a native file: the message authority sends it as
// named inline text, and this adapter must not claim it, or a text file would
// arrive as an opaque blob instead of text the model can read.
func TestTextFileStaysInlineTextAndIsNotClaimedAsFileInput(t *testing.T) {
	adapter := &Adapter{}
	for _, mediaType := range []string{"text/plain", "text/markdown", "text/csv", "text/html", "text/xml", "application/json", "application/x-yaml", "application/sql"} {
		block := seam.ContentBlock{Type: seam.ContentBlockDocument, MediaType: mediaType, Filename: "notes.txt", Size: 12}
		if adapter.SupportsFileInputFor(seam.DispatchRequest{}, block) {
			t.Fatalf("%s is claimed as native file input; the message authority sends UTF-8 text inline", mediaType)
		}
		if adapter.SupportsFileInputFor(seam.DispatchRequest{}, hydratedFileBlock(seam.ContentBlockDocument, mediaType, "notes.txt", "file body")) {
			t.Fatalf("%s is claimed as native file input once hydrated", mediaType)
		}
	}
	raw, _, err := buildRequest(fileInputRequest(seam.ContentBlock{Type: seam.ContentBlockText,
		Text: "[Attached file \"notes.txt\" (text/plain, 9 bytes)]\nfile body\n[End of attached file \"notes.txt\"]\n"}), nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	parts := userTurnWireParts(t, raw)
	if len(parts) != 1 || parts[0].InlineData != nil || !strings.Contains(parts[0].Text, "file body") {
		t.Fatalf("parts = %+v, want the file's text and no inlineData", parts)
	}
}

// The other half of the contract: what the capability refuses, the encoder must
// also refuse, and it must say so on the wire as the explicit text note. ZIP is
// not a Gemini input; neither is an Office document.
func TestUnclaimedMediaIsWithheldByTheEncoder(t *testing.T) {
	adapter := &Adapter{}
	for _, mediaType := range []string{"application/zip", "application/msword", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "application/octet-stream", "image/bmp"} {
		t.Run(mediaType, func(t *testing.T) {
			block := hydratedFileBlock(seam.ContentBlockDocument, mediaType, "file.bin", "marker bytes")
			if adapter.SupportsFileInputFor(seam.DispatchRequest{}, block) {
				t.Fatalf("%s is advertised as native file input", mediaType)
			}
			raw, plan, err := buildRequest(fileInputRequest(block), nil)
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			parts := userTurnWireParts(t, raw)
			for _, part := range parts {
				if part.InlineData != nil {
					t.Fatalf("%s reached the wire as inlineData", mediaType)
				}
			}
			if len(parts) != 1 || !strings.Contains(parts[0].Text, "was not attached as media") {
				t.Fatalf("parts = %+v, want the explicit text note", parts)
			}
			if len(plan.media.withheld) != 1 || plan.media.withheld[0].reason != "media_type_not_accepted_by_gemini" {
				t.Fatalf("withheld = %+v, want one media_type_not_accepted_by_gemini record", plan.media.withheld)
			}
		})
	}
}

// A size the encoder would refuse must not be claimed either: the native answer
// is what makes the message authority skip the local file delivery, so an
// oversized PDF or video has to be declined here to stay usable.
func TestFileInputCapabilityStaysWithinTheEncodersLimits(t *testing.T) {
	adapter := &Adapter{}
	if adapter.SupportsFileInputFor(seam.DispatchRequest{}, seam.ContentBlock{Type: seam.ContentBlockDocument, MediaType: "video/mp4", Size: geminiInlineLimit + 1}) {
		t.Fatal("a video over Gemini's inline limit is claimed as native")
	}
	if adapter.SupportsFileInputFor(seam.DispatchRequest{}, seam.ContentBlock{Type: seam.ContentBlockDocument, MediaType: "application/pdf", Size: geminiPDFInlineLimit + 1}) {
		t.Fatal("a PDF over Gemini's PDF inline limit is claimed as native")
	}
	if adapter.SupportsFileInputFor(seam.DispatchRequest{}, seam.ContentBlock{Type: seam.ContentBlockDocument, MediaType: "video/mp4", Size: 0}) {
		t.Fatal("an empty file is claimed; the encoder refuses empty bytes")
	}
	if !adapter.SupportsFileInputFor(seam.DispatchRequest{}, seam.ContentBlock{Type: seam.ContentBlockDocument, MediaType: "application/pdf", Size: 1024}) {
		t.Fatal("a small PDF is not claimed as native file input")
	}
	// A resource block is text on this wire (parts() sends it as text), and a
	// text block carries no file at all.
	if adapter.SupportsFileInputFor(seam.DispatchRequest{}, seam.ContentBlock{Type: seam.ContentBlockResource, MediaType: "video/mp4", Size: 1024}) {
		t.Fatal("a resource block is claimed as native file input")
	}
	if adapter.SupportsFileInputFor(seam.DispatchRequest{}, seam.ContentBlock{Type: seam.ContentBlockText, MediaType: "video/mp4", Size: 1024}) {
		t.Fatal("a text block is claimed as native file input")
	}
}

// Audio a tool produced is the same wire form as an attached file: an inline
// part after the function response, because a functionResponse itself carries
// JSON only. The tool path does not ask the capability, so this is the encoder's
// own agreement that audio/mpeg is a type it emits.
func TestNativeAudioFromAToolResultStillTravels(t *testing.T) {
	call := seam.ToolCall{ID: "call_audio", Name: "record_audio", Arguments: json.RawMessage(`{"seconds":2}`)}
	audio := hydratedFileBlock(seam.ContentBlockAudio, "audio/mpeg", "clip.mp3", "mp3 marker bytes")
	result := seam.ToolResult{ToolCallID: call.ID, Content: seam.Content{Blocks: []seam.ContentBlock{audio}}}
	response := seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockToolUse, ToolCall: &call}, {Type: seam.ContentBlockToolResult, ToolResult: &result}}}
	req := fileInputRequest(seam.ContentBlock{Type: seam.ContentBlockText, Text: "what did it record?"})
	req.History = seam.Transcript{Entries: []seam.TranscriptEntry{{
		Input: seam.TextContent("record two seconds"), Response: &response}}}
	raw, plan, err := buildRequest(req, nil)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if plan.media.toolParts != 1 || plan.media.bytes != int64(len("mp3 marker bytes")) {
		t.Fatalf("plan media = %+v, want the tool's audio attached once", plan.media)
	}
	if !strings.Contains(string(raw), "audio/mpeg") {
		t.Fatal("the tool result audio did not reach the wire as audio/mpeg")
	}
}

func TestNativeVideoMIMENormalization(t *testing.T) {
	adapter := &Adapter{}
	for _, tc := range []struct{ input, wire string }{
		{"video/quicktime", "video/mov"}, {"video/x-msvideo", "video/avi"}, {"video/x-ms-wmv", "video/wmv"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			block := hydratedFileBlock(seam.ContentBlockDocument, tc.input, "clip", "video marker bytes")
			if !adapter.SupportsFileInputFor(seam.DispatchRequest{}, block) {
				t.Fatal("native video declined")
			}
			blob, _, _, refusal := inlineBlob("user", block)
			if refusal != nil || blob.MimeType != tc.wire {
				t.Fatalf("blob = %+v, refusal = %+v; want %s", blob, refusal, tc.wire)
			}
		})
	}
}
