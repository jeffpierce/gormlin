package openai

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// attachment builds a document block the way the message authority does: an
// immutable object reference, metadata, and the base64 data JSON the PDF path
// already uses.
func attachment(t *testing.T, blockType seam.ContentBlockType, mediaType, name string, payload []byte) seam.ContentBlock {
	t.Helper()
	data, err := json.Marshal(struct {
		Encoding string `json:"encoding"`
		Data     string `json:"data"`
	}{"base64", base64.StdEncoding.EncodeToString(payload)})
	if err != nil {
		t.Fatalf("marshal attachment data: %v", err)
	}
	return seam.ContentBlock{Type: blockType, Filename: name, MediaType: mediaType, Size: int64(len(payload)), Data: data}
}

func subscriptionRequest(model string) seam.DispatchRequest {
	return seam.DispatchRequest{
		Binding:    seam.BindingCoordinate{RouteTypeID: SubscriptionRouteType, VendorModelID: model},
		RouteModel: &seam.RouteModelCoordinate{Capabilities: &seam.ModelCapabilities{InputModalities: []string{"text", "image"}}},
	}
}

// chatRequest is the Chat Completions route; an empty modality list leaves the
// model's capabilities unreported, which is the "unknown" case for audio.
func chatRequest(model string, modalities ...string) seam.DispatchRequest {
	route := &seam.RouteModelCoordinate{}
	if len(modalities) > 0 {
		route.Capabilities = &seam.ModelCapabilities{InputModalities: modalities}
	}
	return seam.DispatchRequest{
		Binding:    seam.BindingCoordinate{RouteTypeID: RouteType, VendorModelID: model},
		RouteModel: route,
	}
}

// The capability is the only selector for native file input (819): the MIME set
// follows OpenAI's file-inputs guide and the route decides which fields exist,
// so a file the route cannot carry is delivered by local tools instead.
func TestSupportsFileInputForChoosesByMediaTypeAndRoute(t *testing.T) {
	pdf := attachment(t, seam.ContentBlockDocument, "application/pdf", "notes.pdf", []byte("%PDF-1.7 data"))
	sheet := attachment(t, seam.ContentBlockDocument,
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "plan.xlsx", []byte("PK sheet"))
	csv := attachment(t, seam.ContentBlockDocument, "text/csv", "rows.csv", []byte("a,b\n1,2\n"))
	zip := attachment(t, seam.ContentBlockDocument, "application/zip", "pack.zip", []byte("PK\x03\x04"))
	binary := attachment(t, seam.ContentBlockDocument, "application/octet-stream", "blob.bin", []byte{0x00, 0x01, 0x02})
	image := attachment(t, seam.ContentBlockImage, "image/png", "shot.png", []byte{0x89, 'P', 'N', 'G'})
	wav := attachment(t, seam.ContentBlockAudio, "audio/wav", "note.wav", []byte("RIFF wav"))
	mp3 := attachment(t, seam.ContentBlockDocument, "audio/mpeg", "note.mp3", []byte("ID3 mp3"))
	ogg := attachment(t, seam.ContentBlockAudio, "audio/ogg", "note.ogg", []byte("OggS"))
	huge := seam.ContentBlock{Type: seam.ContentBlockDocument, Filename: "big.pdf", MediaType: "application/pdf",
		Size: maxSubscriptionFileBytes + 1}

	adapter := &Adapter{}
	cases := []struct {
		name  string
		req   seam.DispatchRequest
		block seam.ContentBlock
		want  bool
	}{
		{"subscription pdf", subscriptionRequest("gpt-6.1-terra"), pdf, true},
		{"subscription spreadsheet", subscriptionRequest("gpt-6.1-terra"), sheet, true},
		{"subscription csv", subscriptionRequest("gpt-6.1-terra"), csv, true},
		{"subscription text stays inline", subscriptionRequest("gpt-6.1-terra"), attachment(t, seam.ContentBlockDocument, "text/plain", "source.weird", []byte("hello")), false},
		{"subscription json stays inline", subscriptionRequest("gpt-6.1-terra"), attachment(t, seam.ContentBlockDocument, "application/json", "source.json", []byte("{}")), false},
		{"unverified numbers", subscriptionRequest("gpt-6.1-terra"), attachment(t, seam.ContentBlockDocument, "application/vnd.apple.numbers", "sheet.numbers", []byte("PK")), false},
		{"compat route", seam.DispatchRequest{Binding: seam.BindingCoordinate{RouteTypeID: "compat", VendorModelID: "gpt-6"}}, pdf, false},
		{"subscription zip", subscriptionRequest("gpt-6.1-terra"), zip, false},
		{"subscription unknown binary", subscriptionRequest("gpt-6.1-terra"), binary, false},
		{"subscription audio is not a responses field", subscriptionRequest("gpt-6.1-terra"), wav, false},
		{"responses pdf", chatRequest("gpt-6.1-terra"), pdf, true},
		{"responses rich document", chatRequest("gpt-6.1-terra"), sheet, true},
		{"chat completions pdf", chatRequest("gpt-4o-audio-preview", "text", "audio"), pdf, true},
		{"chat completions spreadsheet", chatRequest("gpt-4o-audio-preview", "text", "audio"), sheet, false},
		{"chat completions zip", chatRequest("gpt-4o-audio-preview", "text", "audio"), zip, false},
		{"chat audio wav on audio model", chatRequest("gpt-4o-audio-preview", "text", "audio"), wav, true},
		{"chat audio mp3 on audio model", chatRequest("gpt-4o-audio-preview", "text", "audio"), mp3, true},
		{"chat audio on text-only model", chatRequest("gpt-4o", "text"), wav, false},
		{"chat audio with unreported modalities", chatRequest("gpt-4o"), wav, false},
		{"chat audio unsupported type", chatRequest("gpt-4o-audio-preview", "text", "audio"), ogg, false},
		{"over the native file limit", subscriptionRequest("gpt-6.1-terra"), huge, false},
		{"image block", subscriptionRequest("gpt-6.1-terra"), image, false},
	}
	for _, c := range cases {
		if got := adapter.SupportsFileInputFor(c.req, c.block); got != c.want {
			t.Errorf("%s: SupportsFileInputFor = %v, want %v", c.name, got, c.want)
		}
	}
}

// Audio rides the Chat Completions input_audio field: bare base64 and the format
// token, not a data URL. Every other file keeps the data URL form.
func TestSubscriptionFilePartBuildsAudioAndFileParts(t *testing.T) {
	adapter := &Adapter{}
	wavPayload := []byte("RIFF wav bytes")
	wav := attachment(t, seam.ContentBlockAudio, "audio/wav", "note.wav", wavPayload)
	if !adapter.SupportsFileInputFor(chatRequest("gpt-4o-audio-preview", "text", "audio"), wav) {
		t.Fatal("wav is not accepted on an audio chat model")
	}
	part, err := subscriptionFilePart(wav)
	if err != nil {
		t.Fatalf("wav part: %v", err)
	}
	if part.Type != "audio" || part.Filename != "wav" || part.FileData != base64.StdEncoding.EncodeToString(wavPayload) {
		t.Fatalf("wav part = %+v", part)
	}
	if strings.Contains(part.FileData, "data:") {
		t.Fatalf("wav part carries a data URL: %q", part.FileData)
	}

	mp3 := attachment(t, seam.ContentBlockDocument, "audio/mpeg", "note.mp3", []byte("ID3 mp3 bytes"))
	part, err = subscriptionFilePart(mp3)
	if err != nil {
		t.Fatalf("mp3 part: %v", err)
	}
	if part.Type != "audio" || part.Filename != "mp3" {
		t.Fatalf("mp3 part = %+v", part)
	}

	pdf := attachment(t, seam.ContentBlockDocument, "application/pdf", "notes.pdf", []byte("%PDF-1.7 data"))
	part, err = subscriptionFilePart(pdf)
	if err != nil {
		t.Fatalf("pdf part: %v", err)
	}
	if part.Type != "file" || part.Filename != "notes.pdf" ||
		part.FileData != "data:application/pdf;base64,"+base64.StdEncoding.EncodeToString([]byte("%PDF-1.7 data")) {
		t.Fatalf("pdf part = %+v", part)
	}
}

// Removing the narrow MIME allowlist leaves the data checks: a part is only built
// from base64 that decodes to exactly the saved size.
func TestSubscriptionFilePartKeepsDataIntegrity(t *testing.T) {
	saved := attachment(t, seam.ContentBlockDocument, "application/pdf", "notes.pdf", []byte("%PDF-1.7 data"))

	wrongSize := saved
	wrongSize.Size++
	if _, err := subscriptionFilePart(wrongSize); err == nil {
		t.Fatal("size mismatch was accepted")
	}

	notBase64 := saved
	notBase64.Data = json.RawMessage(`{"encoding":"base64","data":"!!!"}`)
	if _, err := subscriptionFilePart(notBase64); err == nil {
		t.Fatal("undecodable payload was accepted")
	}

	empty := saved
	empty.Data = nil
	if _, err := subscriptionFilePart(empty); err == nil {
		t.Fatal("attachment with no data was accepted")
	}

	badName := saved
	badName.Filename = "dir/notes.pdf"
	if _, err := subscriptionFilePart(badName); err == nil {
		t.Fatal("filename with a path separator was accepted")
	}
}

// A message whose only media is audio must keep its parts instead of collapsing
// to its text.
func TestHasFilePartCountsAudio(t *testing.T) {
	if !hasFilePart([]wirePart{{Type: "audio", FileData: "AAAA", Filename: "wav"}}) {
		t.Fatal("audio part was not counted")
	}
	if !hasFilePart([]wirePart{{Type: "text", Text: "hi"}, {Type: "file", FileData: "data:application/pdf;base64,AA=="}}) {
		t.Fatal("file part was not counted")
	}
	if hasFilePart([]wirePart{{Type: "text", Text: "hi"}}) {
		t.Fatal("text-only parts were counted")
	}
}

func TestFileInputChoiceRejectsInvalidFilename(t *testing.T) {
	req := subscriptionRequest("gpt-6.1-terra")
	for _, name := range []string{"", "dir/file.pdf", strings.Repeat("\u754c", 85) + ".pdf"} {
		block := attachment(t, seam.ContentBlockDocument, "application/pdf", name, []byte("%PDF"))
		if ok, reason := fileInputChoice(req, block); ok || reason != "invalid_file_name" {
			t.Fatalf("name %q: native=%v reason=%q", name, ok, reason)
		}
		if _, err := subscriptionFilePart(block); err == nil {
			t.Fatalf("name %q encoded", name)
		}
	}
}
