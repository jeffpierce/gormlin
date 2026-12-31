package openai

import (
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxSubscriptionFileBytes is the per-file bound for a native document or audio
// part. It matches the message authority's native document budget, so a file the
// capability accepts can always be built here and a larger one is delivered by
// local tools instead of failing at encode time.
const maxSubscriptionFileBytes = 20_000_000

// hasFilePart reports whether ordered parts hold a file or audio part: those
// keep the message's multi-part shape instead of collapsing to plain text.
func hasFilePart(parts []wirePart) bool {
	for _, p := range parts {
		if p.Type == "file" || p.Type == "audio" {
			return true
		}
	}
	return false
}

// SupportsFileInputFor answers, from metadata alone, whether this exact route
// carries one attachment natively; the message authority asks it per file while
// planning and, when the answer is false, delivers a tool-readable local file
// instead of a provider field the route would refuse.
//
// What the endpoints take (OpenAI file-inputs guide, 2026-12-31):
//   - the subscription and API Responses endpoints take PDF, the Office and
//     Google document/spreadsheet/presentation formats and CSV/TSV/IIF as
//     input_file (plain text/code stays inline);
//   - Chat Completions takes PDF as a file and WAV/MP3 as input_audio, the
//     audio only on a model whose listed input modalities include "audio".
//
// Everything else -- ZIP, unknown binary, audio on a text-only model -- stays
// false so the file still reaches the operator through local tools.
func (a *Adapter) SupportsFileInputFor(req seam.DispatchRequest, b seam.ContentBlock) bool {
	native, reason := fileInputChoice(req, b)
	if a != nil && a.log != nil {
		a.log.Info("openai file input choice", "receipt", true, "decision_point", "supports_file_input_for",
			"endpoint", fileInputEndpoint(req.Binding), "block_type", string(b.Type),
			"media_type", boundedMediaType(b.MediaType), "bytes", b.Size, "native", native, "reason", reason)
	}
	return native
}

func fileInputChoice(req seam.DispatchRequest, b seam.ContentBlock) (bool, string) {
	if !openAIAttachmentRoute(req.Binding.RouteTypeID) {
		return false, "route_without_native_files"
	}
	if b.Type != seam.ContentBlockDocument && b.Type != seam.ContentBlockAudio {
		return false, "not_a_file_block"
	}
	if !validSubscriptionFilename(b.Filename) {
		return false, "invalid_file_name"
	}
	if b.Size > maxSubscriptionFileBytes {
		return false, "over_native_file_limit"
	}
	responses := fileInputEndpoint(req.Binding) == "responses"
	format := audioFormat(b.MediaType)
	if format != "" || b.Type == seam.ContentBlockAudio {
		switch {
		case format == "":
			return false, "audio_media_type_unsupported"
		case responses:
			return false, "audio_needs_chat_completions"
		case !audioInputModel(req.RouteModel):
			return false, "model_without_audio_input"
		}
		return true, "input_audio_" + format
	}
	if b.MediaType == "application/pdf" {
		return true, "input_file_pdf"
	}
	if !responses {
		return false, "chat_completions_takes_pdf_and_audio_only"
	}
	if richDocumentType(b.MediaType) {
		return true, "input_file_document"
	}
	return false, "media_type_not_accepted"
}

// fileInputEndpoint names the endpoint this binding sends to. Subscription
// bindings always use Responses; an API binding uses it only for the models
// responses_request.go maps there.
func fileInputEndpoint(binding seam.BindingCoordinate) string {
	if binding.RouteTypeID == SubscriptionRouteType || usesResponsesAPI(binding.VendorModelID) {
		return "responses"
	}
	return "chat_completions"
}

// audioInputModel reports a listed audio input modality. Unlike images there is
// no "unknown means try it" fallback: input_audio on a text-only model is a
// certain provider rejection, and local delivery still carries the file.
func audioInputModel(route *seam.RouteModelCoordinate) bool {
	if route == nil || route.Capabilities == nil {
		return false
	}
	for _, modality := range route.Capabilities.InputModalities {
		if modality == "audio" {
			return true
		}
	}
	return false
}

// audioFormat is the input_audio format token for a supported audio media type.
func audioFormat(mediaType string) string {
	switch mediaType {
	case "audio/wav", "audio/x-wav", "audio/wave", "audio/vnd.wave":
		return "wav"
	case "audio/mpeg", "audio/mp3", "audio/x-mpeg", "audio/mpeg3":
		return "mp3"
	}
	return ""
}

// richDocumentType reports rich documents and spreadsheets sent as input_file.
// Other text/code is delivered inline by the message authority.
func richDocumentType(mediaType string) bool {
	switch mediaType {
	case "text/csv", "text/tab-separated-values", "application/msword", "application/rtf",
		"application/vnd.ms-excel", "application/vnd.ms-powerpoint",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		"application/vnd.openxmlformats-officedocument.presentationml.presentation",
		"application/vnd.oasis.opendocument.text",
		"application/vnd.apple.pages", "application/vnd.apple.keynote",
		"application/vnd.google-apps.document", "application/vnd.google-apps.spreadsheet",
		"application/vnd.google-apps.presentation":
		return true
	}
	return false
}

func boundedMediaType(mediaType string) string {
	if len(mediaType) > 120 {
		return mediaType[:120] + "..."
	}
	return mediaType
}

// subscriptionFilePart builds the wire part for an attachment the capability
// accepted: SupportsFileInputFor is the only type selector, so what is left here
// is the data itself. Audio keeps a bare base64 payload plus the input_audio
// format token; every other file keeps the data URL form.
func subscriptionFilePart(block seam.ContentBlock) (wirePart, error) {
	if !validSubscriptionFilename(block.Filename) {
		return wirePart{}, refuse("invalid_file_name")
	}
	var payload struct{ Encoding, Data string }
	if len(block.Data) == 0 || json.Unmarshal(block.Data, &payload) != nil || payload.Encoding != "base64" || payload.Data == "" {
		return wirePart{}, refuse("file_data_invalid")
	}
	if len(payload.Data) > maxSubscriptionFileBytes*4/3+8 {
		return wirePart{}, refuse("file_too_large")
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(payload.Data)
	if err != nil || len(decoded) == 0 {
		return wirePart{}, refuse("file_data_invalid")
	}
	if len(decoded) > maxSubscriptionFileBytes {
		return wirePart{}, refuse("file_too_large")
	}
	if block.Size > 0 && block.Size != int64(len(decoded)) {
		return wirePart{}, refuse("file_data_invalid")
	}
	if format := audioFormat(block.MediaType); format != "" {
		return wirePart{Type: "audio", FileData: payload.Data, Filename: format}, nil
	}
	return wirePart{Type: "file", Filename: block.Filename, FileData: "data:" + block.MediaType + ";base64," + payload.Data}, nil
}

func validSubscriptionFilename(name string) bool {
	return name != "" && !strings.ContainsAny(name, "/\\\r\n") && len(name) <= 255
}
